package tigerbeetle

import (
	"context"
	"crypto/sha256"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	tb "github.com/tigerbeetle/tigerbeetle-go"
)

type Projector struct {
	pool   *pgxpool.Pool
	client tb.Client
}

func NewProjector(pool *pgxpool.Pool, clusterID, addresses string) (*Projector, error) {
	cluster, err := strconv.ParseUint(clusterID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid TigerBeetle cluster ID")
	}
	if addresses == "" {
		return nil, fmt.Errorf("TigerBeetle replica addresses are required")
	}
	client, err := tb.NewClient(tb.ToUint128(cluster), addresses)
	if err != nil {
		return nil, err
	}
	return &Projector{pool: pool, client: client}, nil
}

func (p *Projector) Close() {
	if p.client != nil {
		p.client.Close()
	}
}

type row struct {
	transactionID string
	status        string
	kind          string
	entryID       int64
	accountID     string
	normalBalance string
	direction     string
	amount        uint64
}

type transaction struct {
	id     string
	status string
	kind   string
	rows   []row
}

func uuid128(value string) (tb.Uint128, error) {
	return tb.HexStringToUint128(strings.ReplaceAll(value, "-", ""))
}

func derived128(parts ...string) tb.Uint128 {
	digest := sha256.Sum256([]byte(strings.Join(parts, ":")))
	return tb.BytesToUint128([16]byte(digest[:16]))
}

func code(value string) uint16 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(value))
	return uint16(hash.Sum32())
}

// SyncOnce projects a bounded batch. TigerBeetle operations are idempotent;
// recording the projection checkpoint happens only after the full batch succeeds.
func (p *Projector) SyncOnce(ctx context.Context) (bool, error) {
	rows, err := p.pool.Query(ctx, `SELECT t.id, t.status, t.kind, e.id, e.account_id,
		a.normal_balance, e.direction, e.amount_minor::text FROM ledger_transactions t
		JOIN ledger_entries e ON e.transaction_id=t.id JOIN accounts a ON a.id=e.account_id
		LEFT JOIN ledger_projections pr ON pr.transaction_id=t.id
		WHERE pr.transaction_id IS NULL OR pr.projected_status<>t.status
		ORDER BY t.created_at, e.id LIMIT 500`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	transactions := []transaction{}
	byID := map[string]int{}
	for rows.Next() {
		var item row
		var amount string
		if err := rows.Scan(&item.transactionID, &item.status, &item.kind, &item.entryID,
			&item.accountID, &item.normalBalance, &item.direction, &amount); err != nil {
			return false, err
		}
		item.amount, err = strconv.ParseUint(amount, 10, 64)
		if err != nil {
			return false, err
		}
		index, ok := byID[item.transactionID]
		if !ok {
			index = len(transactions)
			byID[item.transactionID] = index
			transactions = append(transactions, transaction{id: item.transactionID, status: item.status, kind: item.kind})
		}
		transactions[index].rows = append(transactions[index].rows, item)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(transactions) == 0 {
		return false, nil
	}
	accounts := []tb.Account{}
	seenAccounts := map[string]bool{}
	transfers := []tb.Transfer{}
	for _, tx := range transactions {
		previousStatus := ""
		if err := p.pool.QueryRow(ctx, `SELECT projected_status FROM ledger_projections WHERE transaction_id=$1`, tx.id).Scan(&previousStatus); err != nil {
			previousStatus = ""
		}
		for _, item := range tx.rows {
			accountID, err := uuid128(item.accountID)
			if err != nil {
				return false, err
			}
			if !seenAccounts[item.accountID] {
				flags := tb.AccountFlags{Linked: true, History: true}
				if item.normalBalance == "credit" {
					flags.DebitsMustNotExceedCredits = true
				} else {
					flags.CreditsMustNotExceedDebits = true
				}
				accounts = append(accounts, tb.Account{ID: accountID, Ledger: 1, Code: code(item.accountID), Flags: flags.ToUint16()})
				seenAccounts[item.accountID] = true
			}
		}
		// Build paired transfers from the immutable entries.
		var debits, credits []row
		for _, item := range tx.rows {
			if item.direction == "debit" {
				debits = append(debits, item)
			} else {
				credits = append(credits, item)
			}
		}
		if len(debits) == 0 || len(credits) == 0 {
			return false, fmt.Errorf("transaction %s lacks debit or credit entries", tx.id)
		}
		// A transaction can contain multiple debits and credits. Create one
		// transfer per entry against a deterministic zero-sum clearing account
		// is not acceptable; instead preserve exact entries by pairing amounts
		// using a residual algorithm that never changes economic totals.
		pairs := splitEntries(debits, credits)
		for pairIndex, pair := range pairs {
			debitID, _ := uuid128(pair.debit.accountID)
			creditID, _ := uuid128(pair.credit.accountID)
			baseID := derived128(tx.id, strconv.Itoa(pairIndex), pair.debit.accountID, pair.credit.accountID)
			transfer := tb.Transfer{ID: baseID, DebitAccountID: debitID, CreditAccountID: creditID,
				Amount: tb.ToUint128(pair.amount), Ledger: 1, Code: code(tx.kind), UserData128: mustUUID(tx.id)}
			if previousStatus == "pending" {
				transfer.PendingID = baseID
				transfer.ID = derived128(tx.id, strconv.Itoa(pairIndex), tx.status)
				transfer.Amount = tb.ToUint128(pair.amount)
				if tx.status == "posted" {
					transfer.Flags = tb.TransferFlags{PostPendingTransfer: true, Linked: true}.ToUint16()
				} else if tx.status == "reversed" {
					transfer.Flags = tb.TransferFlags{VoidPendingTransfer: true, Linked: true}.ToUint16()
				}
			} else {
				transfer.ID = baseID
				if tx.status == "pending" {
					transfer.Flags = tb.TransferFlags{Pending: true, Linked: true}.ToUint16()
				} else {
					transfer.Flags = tb.TransferFlags{Linked: true}.ToUint16()
				}
			}
			transfers = append(transfers, transfer)
		}
	}
	if len(accounts) > 0 {
		accounts[len(accounts)-1].Flags &^= tb.AccountFlags{Linked: true}.ToUint16()
		results, err := p.client.CreateAccounts(accounts)
		if err != nil {
			return false, err
		}
		for _, result := range results {
			if result.Status != tb.AccountCreated && result.Status != tb.AccountExists {
				return false, fmt.Errorf("TigerBeetle account creation failed: %s", result.Status)
			}
		}
	}
	if len(transfers) > 0 {
		transfers[len(transfers)-1].Flags &^= tb.TransferFlags{Linked: true}.ToUint16()
		results, err := p.client.CreateTransfers(transfers)
		if err != nil {
			return false, err
		}
		for _, result := range results {
			if result.Status != tb.TransferCreated && result.Status != tb.TransferExists {
				return false, fmt.Errorf("TigerBeetle transfer creation failed: %s", result.Status)
			}
		}
	}
	dbTx, err := p.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = dbTx.Rollback(ctx) }()
	for _, tx := range transactions {
		if _, err := dbTx.Exec(ctx, `INSERT INTO ledger_projections(transaction_id, projected_status)
			VALUES($1,$2) ON CONFLICT(transaction_id) DO UPDATE SET projected_status=EXCLUDED.projected_status, projected_at=now()`, tx.id, tx.status); err != nil {
			return false, err
		}
	}
	return true, dbTx.Commit(ctx)
}

func mustUUID(value string) tb.Uint128 {
	result, _ := uuid128(value)
	return result
}

type pair struct {
	debit, credit row
	amount        uint64
}

// splitEntries matches residuals without changing any account's total debit or
// credit. It is deterministic and supports many-to-many journal transactions.
func splitEntries(debits, credits []row) []pair {
	result := []pair{}
	i, j := 0, 0
	debitRemaining := debits[0].amount
	creditRemaining := credits[0].amount
	for i < len(debits) && j < len(credits) {
		amount := debitRemaining
		if creditRemaining < amount {
			amount = creditRemaining
		}
		result = append(result, pair{debit: debits[i], credit: credits[j], amount: amount})
		debitRemaining -= amount
		creditRemaining -= amount
		if debitRemaining == 0 {
			i++
			if i < len(debits) {
				debitRemaining = debits[i].amount
			}
		}
		if creditRemaining == 0 {
			j++
			if j < len(credits) {
				creditRemaining = credits[j].amount
			}
		}
	}
	return result
}

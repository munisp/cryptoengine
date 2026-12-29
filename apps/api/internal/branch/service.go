package branch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/ledgercore"
)

type Service struct {
	pool   *pgxpool.Pool
	btcPay adapters.BTCPayPort
}

func NewService(pool *pgxpool.Pool, btcPay adapters.BTCPayPort) *Service {
	return &Service{pool: pool, btcPay: btcPay}
}

func (s *Service) Branches(ctx context.Context) ([]domain.Branch, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, code, name, address, latitude::text, longitude::text, status FROM branches ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.Branch{}
	for rows.Next() {
		var item domain.Branch
		if err := rows.Scan(&item.ID, &item.Code, &item.Name, &item.Address, &item.Latitude, &item.Longitude, &item.Status); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) Orders(ctx context.Context, branchID string) ([]domain.OTCOrder, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, branch_id, user_id, side, asset, network, cash_amount_minor::text,
		payout_atomic::text, destination_address, status, provider_reference, provider_mode, created_at
		FROM otc_orders WHERE ($1='' OR branch_id= NULLIF($1,'')::uuid) ORDER BY created_at DESC LIMIT 100`, branchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.OTCOrder{}
	for rows.Next() {
		var item domain.OTCOrder
		var created time.Time
		if err := rows.Scan(&item.ID, &item.BranchID, &item.UserID, &item.Side, &item.Asset, &item.Network,
			&item.CashAmountMinor, &item.PayoutAtomic, &item.DestinationAddress, &item.Status,
			&item.ProviderReference, &item.ProviderMode, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) CreateOrder(ctx context.Context, tellerID string, input domain.OTCRequest) (domain.OTCOrder, error) {
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.OTCOrder{}, domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	canonical, _ := json.Marshal(input)
	requestHash := sha256.Sum256(canonical)
	requestHashText := hex.EncodeToString(requestHash[:])
	orderID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("anytime:otc:"+tellerID+":"+input.IdempotencyKey)).String()
	var existingHash string
	if err := s.pool.QueryRow(ctx, `SELECT request_hash FROM otc_orders WHERE teller_id=$1 AND idempotency_key=$2`, tellerID, input.IdempotencyKey).Scan(&existingHash); err == nil {
		if existingHash != requestHashText {
			return domain.OTCOrder{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different OTC instructions")
		}
		orders, err := s.Orders(ctx, input.BranchID)
		if err != nil {
			return domain.OTCOrder{}, err
		}
		for _, order := range orders {
			if order.ID == orderID {
				return order, nil
			}
		}
		return domain.OTCOrder{}, domain.NewError("not_found", "Existing OTC order could not be loaded")
	}
	if input.Side != "buy" && input.Side != "sell" {
		return domain.OTCOrder{}, domain.NewError("validation", "OTC side must be buy or sell")
	}
	if input.Asset != "USDC" && input.Asset != "USDT" {
		return domain.OTCOrder{}, domain.NewError("validation", "OTC asset must be USDC or USDT")
	}
	if !ledgercore.ValidateAddress(input.Network, input.DestinationAddress) {
		return domain.OTCOrder{}, domain.NewError("invalid_address", "A valid destination address is required")
	}
	if err := ledger.ValidateAmount(input.CashAmountMinor, 5_000_000); err != nil || input.CashAmountMinor < 500 {
		return domain.OTCOrder{}, domain.NewError("validation", "OTC cash amount must be between 500 and 5,000,000 minor units")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.OTCOrder{}, err
	}
	if err := ledger.RequireApprovedCustomerTx(ctx, tx, input.CustomerUserID); err != nil {
		_ = tx.Rollback(ctx)
		return domain.OTCOrder{}, err
	}
	var branchStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM branches WHERE id=$1`, input.BranchID).Scan(&branchStatus); err != nil || branchStatus != "active" {
		_ = tx.Rollback(ctx)
		return domain.OTCOrder{}, domain.NewError("branch_unavailable", "Branch is not active")
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.OTCOrder{}, err
	}
	providerReference, err := s.btcPay.CreateInvoice(ctx, orderID, strconv.FormatUint(input.CashAmountMinor, 10), input.Asset)
	if err != nil {
		return domain.OTCOrder{}, domain.NewError("provider_unavailable", "BTCPay settlement invoice could not be created")
	}
	fee := input.CashAmountMinor * 4 / 100
	net := input.CashAmountMinor - fee
	payout := net * 10_000
	tx, err = s.pool.Begin(ctx)
	if err != nil {
		return domain.OTCOrder{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var vaultID, fboID, vendorID, revenueID string
	for kind, target := range map[string]*string{
		"branch_vault": &vaultID, "fbo_settlement": &fboID, "vendor_fee_payable": &vendorID, "revenue_fees": &revenueID,
	} {
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind=$1 FOR UPDATE`, kind).Scan(target); err != nil {
			return domain.OTCOrder{}, err
		}
	}
	entries := []ledger.Entry{}
	if input.Side == "buy" {
		entries = []ledger.Entry{
			{AccountID: vaultID, Direction: "debit", AmountMinor: strconv.FormatUint(input.CashAmountMinor, 10)},
			{AccountID: vendorID, Direction: "credit", AmountMinor: strconv.FormatUint(net, 10)},
			{AccountID: revenueID, Direction: "credit", AmountMinor: strconv.FormatUint(fee, 10)},
		}
	} else {
		entries = []ledger.Entry{
			{AccountID: fboID, Direction: "debit", AmountMinor: strconv.FormatUint(input.CashAmountMinor, 10)},
			{AccountID: vaultID, Direction: "credit", AmountMinor: strconv.FormatUint(net, 10)},
			{AccountID: revenueID, Direction: "credit", AmountMinor: strconv.FormatUint(fee, 10)},
		}
	}
	result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
		Reference: "branch_otc:" + orderID, IdempotencyKey: "branch_otc:" + orderID,
		Kind: "branch_otc_" + input.Side, Entries: entries,
		Metadata: map[string]string{"branchId": input.BranchID, "tellerId": tellerID},
	})
	if err != nil {
		return domain.OTCOrder{}, err
	}
	item := domain.OTCOrder{ID: orderID, BranchID: input.BranchID, UserID: input.CustomerUserID,
		Side: input.Side, Asset: input.Asset, Network: input.Network,
		CashAmountMinor: strconv.FormatUint(input.CashAmountMinor, 10), PayoutAtomic: strconv.FormatUint(payout, 10),
		DestinationAddress: strings.TrimSpace(input.DestinationAddress), Status: "completed",
		ProviderReference: providerReference, ProviderMode: s.btcPay.Mode(), CreatedAt: ledger.Now()}
	if _, err := tx.Exec(ctx, `INSERT INTO otc_orders(id, branch_id, user_id, teller_id, side, asset,
		network, cash_amount_minor, payout_atomic, destination_address, status, provider_reference, provider_mode, ledger_transaction_id,
		idempotency_key, request_hash) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, item.ID, item.BranchID, item.UserID,
		tellerID, item.Side, item.Asset, item.Network, item.CashAmountMinor, item.PayoutAtomic,
		item.DestinationAddress, item.Status, item.ProviderReference, item.ProviderMode, result.TransactionID,
		input.IdempotencyKey, requestHashText); err != nil {
		return domain.OTCOrder{}, err
	}
	if input.CashAmountMinor > 1_000_000 {
		if _, err := tx.Exec(ctx, `INSERT INTO compliance_cases(id, user_id, kind, status, severity, due_at, created_by, payload)
			VALUES($1,$2,'ctr','open','high',now()+interval '24 hours',$3,$4)`, uuid.NewString(), item.UserID, tellerID,
			map[string]any{"otcOrderId": item.ID, "branchId": item.BranchID, "cashAmountMinor": item.CashAmountMinor, "threshold": "over 10000 USD"}); err != nil {
			return domain.OTCOrder{}, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO notifications(id, user_id, kind, title, body) VALUES($1,$2,'branch_otc','Branch order completed',$3)`,
		uuid.NewString(), item.UserID, "Your "+item.Side+" order is recorded with reference "+item.ProviderReference); err != nil {
		return domain.OTCOrder{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.OTCOrder{}, err
	}
	return item, nil
}

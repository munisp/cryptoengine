package wallet

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type Service struct {
	pool           *pgxpool.Pool
	chain          adapters.ChainPort
	allowSimulator bool
}

func NewService(pool *pgxpool.Pool, chain adapters.ChainPort, allowSimulator bool) *Service {
	return &Service{pool: pool, chain: chain, allowSimulator: allowSimulator}
}

func validSignedPayload(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) < 16 || len(value) > 1_000_000 {
		return false
	}
	if strings.HasPrefix(value, "0x") {
		decoded, err := hex.DecodeString(strings.TrimPrefix(value, "0x"))
		return err == nil && len(decoded) > 0
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	return err == nil && len(decoded) > 0
}

func requiredConfirmations(network string) int {
	threshold := map[string]int{"ethereum": 12, "solana": 32, "tron": 20, "bitcoin": 6, "litecoin": 12, "xrp": 20}[network]
	if threshold == 0 {
		return 12
	}
	return threshold
}

const broadcastColumns = `id,wallet_id,payload_hash,COALESCE(transaction_hash,''),status,confirmations,provider_reference,
	COALESCE(failure_reason,''),required_confirmations,COALESCE(network_fee_atomic::text,''),COALESCE(nonce::text,''),resource_budget,
	COALESCE(replacement_hash,''),provider_observed_at,version,created_at`

func (s *Service) Broadcast(ctx context.Context, userID string, input domain.BroadcastRequest) (domain.WalletBroadcast, error) {
	if s.chain.Mode() == "simulator" && !s.allowSimulator {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "A live blockchain relay is required")
	}
	input.SignedPayload = strings.TrimSpace(input.SignedPayload)
	if !validSignedPayload(input.SignedPayload) {
		return domain.WalletBroadcast{}, domain.NewError("validation", "Signed payload must be non-empty hexadecimal or base64 transaction bytes")
	}
	if input.ResourceBudget == nil {
		input.ResourceBudget = map[string]any{}
	}
	resourceJSON, err := json.Marshal(input.ResourceBudget)
	if err != nil || len(resourceJSON) > 16*1024 {
		return domain.WalletBroadcast{}, domain.NewError("validation", "Resource budget must be valid JSON no larger than 16 KiB")
	}
	var network string
	if err := s.pool.QueryRow(ctx, `SELECT network FROM wallets WHERE id=$1 AND user_id=$2`, input.WalletID, userID).Scan(&network); err != nil {
		return domain.WalletBroadcast{}, domain.NewError("not_found", "Wallet not found")
	}
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT enabled FROM feature_flags WHERE key='wallet.broadcast'`).Scan(&enabled); err != nil || !enabled {
		return domain.WalletBroadcast{}, domain.NewError("broadcast_disabled", "Signed transaction broadcast is disabled")
	}
	hash := sha256.Sum256([]byte(network + ":" + input.SignedPayload))
	payloadHash := hex.EncodeToString(hash[:])
	if existing, err := s.byHash(ctx, userID, payloadHash); err == nil {
		return existing, nil
	}
	id := uuid.NewString()
	_, err = s.pool.Exec(ctx, `INSERT INTO wallet_broadcasts(id,user_id,wallet_id,signed_payload,payload_hash,status,provider_reference,
		required_confirmations,network_fee_atomic,nonce,resource_budget) VALUES($1,$2,$3,$4,$5,'queued',$6,$7,$8,$9,$10)`,
		id, userID, input.WalletID, input.SignedPayload, payloadHash, "pending:"+id, requiredConfirmations(network),
		uintString(input.NetworkFeeAtomic), uintString(input.Nonce), resourceJSON)
	if err != nil {
		return domain.WalletBroadcast{}, err
	}
	if err := s.insertEvent(ctx, id, "", "queued", 0, "", map[string]any{"network": network, "providerMode": s.chain.Mode()}); err != nil {
		return domain.WalletBroadcast{}, err
	}
	result, err := s.chain.Broadcast(ctx, network, input.SignedPayload, id)
	if err != nil {
		_ = s.transition(ctx, id, "failed", 0, "", "", "provider_unavailable", map[string]any{"operation": "broadcast"})
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain relay rejected or could not reach the signed transaction")
	}
	if err := s.transition(ctx, id, "broadcast", 0, result.TransactionHash, "", "", map[string]any{"providerReference": result.ProviderReference}); err != nil {
		return domain.WalletBroadcast{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET provider_reference=$2 WHERE id=$1`, id, result.ProviderReference); err != nil {
		return domain.WalletBroadcast{}, err
	}
	return s.byID(ctx, userID, id)
}

func uintString(value uint64) string {
	if value == 0 {
		return "0"
	}
	return strconv.FormatUint(value, 10)
}

func validTransition(from, to string) bool {
	if from == to {
		return true
	}
	allowed := map[string]map[string]bool{
		"queued":    {"broadcast": true, "failed": true},
		"broadcast": {"confirmed": true, "failed": true, "dropped": true, "replaced": true, "reorged": true},
		"replaced":  {"broadcast": true, "confirmed": true, "failed": true, "dropped": true, "reorged": true},
		"reorged":   {"broadcast": true, "confirmed": true, "failed": true, "dropped": true, "replaced": true},
		"failed":    {"broadcast": true},
		"dropped":   {"broadcast": true},
		"confirmed": {"reorged": true},
	}
	return allowed[from][to]
}

func (s *Service) transition(ctx context.Context, id, status string, confirmations int, transactionHash, replacementHash, failureReason string, detail map[string]any) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current string
	if err := tx.QueryRow(ctx, `SELECT status FROM wallet_broadcasts WHERE id=$1 FOR UPDATE`, id).Scan(&current); err != nil {
		return err
	}
	if !validTransition(current, status) {
		return domain.NewError("invalid_state", "Blockchain provider attempted an invalid lifecycle transition from "+current+" to "+status)
	}
	encoded, _ := json.Marshal(detail)
	if _, err := tx.Exec(ctx, `UPDATE wallet_broadcasts SET status=$2,confirmations=$3,
		transaction_hash=CASE WHEN $4='' THEN transaction_hash ELSE $4 END,
		replacement_hash=CASE WHEN $5='' THEN replacement_hash ELSE $5 END,failure_reason=NULLIF($6,''),
		provider_observed_at=now(),version=version+1,updated_at=now() WHERE id=$1`, id, status, confirmations, transactionHash, replacementHash, failureReason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO wallet_broadcast_events(broadcast_id,from_status,to_status,confirmations,transaction_hash,detail)
		VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`, id, current, status, confirmations, transactionHash, encoded); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) insertEvent(ctx context.Context, id, from, to string, confirmations int, hash string, detail map[string]any) error {
	encoded, _ := json.Marshal(detail)
	_, err := s.pool.Exec(ctx, `INSERT INTO wallet_broadcast_events(broadcast_id,from_status,to_status,confirmations,transaction_hash,detail)
		VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`, id, from, to, confirmations, hash, encoded)
	return err
}

func (s *Service) Refresh(ctx context.Context, userID, broadcastID string) (domain.WalletBroadcast, error) {
	var network, txHash string
	if err := s.pool.QueryRow(ctx, `SELECT w.network,COALESCE(b.transaction_hash,'') FROM wallet_broadcasts b
		JOIN wallets w ON w.id=b.wallet_id WHERE b.id=$1 AND b.user_id=$2`, broadcastID, userID).Scan(&network, &txHash); err != nil || txHash == "" {
		return domain.WalletBroadcast{}, domain.NewError("not_found", "Broadcast transaction not found")
	}
	result, err := s.chain.TransactionStatus(ctx, network, txHash)
	if err != nil {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain confirmation lookup failed")
	}
	threshold := requiredConfirmations(network)
	status := result.Status
	switch status {
	case "confirmed":
		if result.Confirmations < threshold {
			status = "broadcast"
		}
	case "broadcast", "failed", "dropped", "replaced", "reorged":
	default:
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain provider returned an unsupported transaction status")
	}
	if status == "broadcast" && result.Confirmations >= threshold {
		status = "confirmed"
	}
	observedHash := txHash
	if status == "replaced" && result.ReplacementHash != "" {
		observedHash = result.ReplacementHash
	}
	if err := s.transition(ctx, broadcastID, status, result.Confirmations, observedHash, result.ReplacementHash, result.FailureReason,
		map[string]any{"network": network, "requiredConfirmations": threshold}); err != nil {
		return domain.WalletBroadcast{}, err
	}
	return s.byID(ctx, userID, broadcastID)
}

func (s *Service) Retry(ctx context.Context, userID, broadcastID string) (domain.WalletBroadcast, error) {
	if s.chain.Mode() == "simulator" && !s.allowSimulator {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "A live blockchain relay is required")
	}
	var network, payload, status string
	if err := s.pool.QueryRow(ctx, `SELECT w.network,b.signed_payload,b.status FROM wallet_broadcasts b
		JOIN wallets w ON w.id=b.wallet_id WHERE b.id=$1 AND b.user_id=$2`, broadcastID, userID).Scan(&network, &payload, &status); err != nil {
		return domain.WalletBroadcast{}, domain.NewError("not_found", "Broadcast transaction not found")
	}
	if status != "failed" && status != "dropped" && status != "reorged" {
		return domain.WalletBroadcast{}, domain.NewError("invalid_state", "Only failed, dropped, or reorged transactions can be rebroadcast")
	}
	result, err := s.chain.Broadcast(ctx, network, payload, broadcastID+":retry:"+uuid.NewString())
	if err != nil {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain relay rejected or could not reach the signed transaction")
	}
	if err := s.transition(ctx, broadcastID, "broadcast", 0, result.TransactionHash, "", "", map[string]any{"retry": true, "providerReference": result.ProviderReference}); err != nil {
		return domain.WalletBroadcast{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET provider_reference=$2 WHERE id=$1`, broadcastID, result.ProviderReference); err != nil {
		return domain.WalletBroadcast{}, err
	}
	return s.byID(ctx, userID, broadcastID)
}

func (s *Service) Reconcile(ctx context.Context, userID string, limit int) (map[string]int, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM wallet_broadcasts WHERE user_id=$1 AND status IN ('broadcast','replaced','reorged')
		ORDER BY updated_at LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	summary := map[string]int{"examined": len(ids), "updated": 0, "failed": 0}
	for _, id := range ids {
		if _, err := s.Refresh(ctx, userID, id); err != nil {
			summary["failed"]++
		} else {
			summary["updated"]++
		}
	}
	return summary, nil
}

func (s *Service) ReconcileAll(ctx context.Context) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT user_id FROM wallet_broadcasts WHERE status IN ('broadcast','replaced','reorged')`)
	if err != nil {
		return
	}
	userIDs := []string{}
	for rows.Next() {
		var userID string
		if rows.Scan(&userID) == nil {
			userIDs = append(userIDs, userID)
		}
	}
	rows.Close()
	for _, userID := range userIDs {
		_, _ = s.Reconcile(ctx, userID, 100)
	}
}

func (s *Service) List(ctx context.Context, userID string) ([]domain.WalletBroadcast, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+broadcastColumns+` FROM wallet_broadcasts WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.WalletBroadcast{}
	for rows.Next() {
		item, err := scanBroadcast(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) byHash(ctx context.Context, userID, hash string) (domain.WalletBroadcast, error) {
	return scanBroadcast(s.pool.QueryRow(ctx, `SELECT `+broadcastColumns+` FROM wallet_broadcasts WHERE user_id=$1 AND payload_hash=$2`, userID, hash))
}

func (s *Service) byID(ctx context.Context, userID, id string) (domain.WalletBroadcast, error) {
	return scanBroadcast(s.pool.QueryRow(ctx, `SELECT `+broadcastColumns+` FROM wallet_broadcasts WHERE user_id=$1 AND id=$2`, userID, id))
}

func scanBroadcast(row interface{ Scan(...any) error }) (domain.WalletBroadcast, error) {
	var item domain.WalletBroadcast
	var created time.Time
	var observed *time.Time
	var resource []byte
	err := row.Scan(&item.ID, &item.WalletID, &item.PayloadHash, &item.TransactionHash, &item.Status, &item.Confirmations,
		&item.ProviderReference, &item.FailureReason, &item.RequiredConfirmations, &item.NetworkFeeAtomic, &item.Nonce,
		&resource, &item.ReplacementHash, &observed, &item.Version, &created)
	if err == nil {
		if err := json.Unmarshal(resource, &item.ResourceBudget); err != nil {
			return item, err
		}
	}
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	if observed != nil {
		item.ProviderObservedAt = observed.UTC().Format(time.RFC3339)
	}
	return item, err
}

func (s *Service) Events(ctx context.Context, userID, broadcastID string) ([]domain.WalletBroadcastEvent, error) {
	var owned bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_broadcasts WHERE id=$1 AND user_id=$2)`, broadcastID, userID).Scan(&owned); err != nil || !owned {
		return nil, domain.NewError("not_found", "Broadcast transaction not found")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,COALESCE(from_status,''),to_status,confirmations,COALESCE(transaction_hash,''),detail,created_at
		FROM wallet_broadcast_events WHERE broadcast_id=$1 ORDER BY id`, broadcastID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.WalletBroadcastEvent{}
	for rows.Next() {
		var item domain.WalletBroadcastEvent
		var created time.Time
		var detail []byte
		if err := rows.Scan(&item.ID, &item.FromStatus, &item.ToStatus, &item.Confirmations, &item.TransactionHash, &detail, &created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(detail, &item.Detail); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

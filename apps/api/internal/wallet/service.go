package wallet

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

func (s *Service) Broadcast(ctx context.Context, userID string, input domain.BroadcastRequest) (domain.WalletBroadcast, error) {
	if s.chain.Mode() == "simulator" && !s.allowSimulator {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "A live blockchain relay is required")
	}
	input.SignedPayload = strings.TrimSpace(input.SignedPayload)
	if !validSignedPayload(input.SignedPayload) {
		return domain.WalletBroadcast{}, domain.NewError("validation", "Signed payload must be non-empty hexadecimal or base64 transaction bytes")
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
	_, err := s.pool.Exec(ctx, `INSERT INTO wallet_broadcasts(id, user_id, wallet_id, signed_payload, payload_hash, status, provider_reference)
		VALUES($1,$2,$3,$4,$5,'queued',$6)`, id, userID, input.WalletID, input.SignedPayload, payloadHash, "pending:"+id)
	if err != nil {
		return domain.WalletBroadcast{}, err
	}
	result, err := s.chain.Broadcast(ctx, network, input.SignedPayload, id)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET status='failed', failure_reason='provider_unavailable', updated_at=now() WHERE id=$1`, id)
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain relay rejected or could not reach the signed transaction")
	}
	_, err = s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET status='broadcast', transaction_hash=$2,
		provider_reference=$3, updated_at=now() WHERE id=$1`, id, result.TransactionHash, result.ProviderReference)
	if err != nil {
		return domain.WalletBroadcast{}, err
	}
	return s.byHash(ctx, userID, payloadHash)
}

func (s *Service) Refresh(ctx context.Context, userID, broadcastID string) (domain.WalletBroadcast, error) {
	var network, txHash string
	if err := s.pool.QueryRow(ctx, `SELECT w.network, COALESCE(b.transaction_hash,'') FROM wallet_broadcasts b
		JOIN wallets w ON w.id=b.wallet_id WHERE b.id=$1 AND b.user_id=$2`, broadcastID, userID).Scan(&network, &txHash); err != nil || txHash == "" {
		return domain.WalletBroadcast{}, domain.NewError("not_found", "Broadcast transaction not found")
	}
	result, err := s.chain.TransactionStatus(ctx, network, txHash)
	if err != nil {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain confirmation lookup failed")
	}
	threshold := map[string]int{"ethereum": 12, "solana": 32, "tron": 20, "bitcoin": 6, "litecoin": 12, "xrp": 20}[network]
	if threshold == 0 {
		threshold = 12
	}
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
	if status == "replaced" && result.ReplacementHash != "" {
		txHash = result.ReplacementHash
	}
	_, err = s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET status=$2, confirmations=$3, transaction_hash=$4,
		failure_reason=NULLIF($5,''), updated_at=now() WHERE id=$1`, broadcastID, status, result.Confirmations, txHash, result.FailureReason)
	if err != nil {
		return domain.WalletBroadcast{}, err
	}
	return s.byID(ctx, userID, broadcastID)
}

func (s *Service) Retry(ctx context.Context, userID, broadcastID string) (domain.WalletBroadcast, error) {
	if s.chain.Mode() == "simulator" && !s.allowSimulator {
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "A live blockchain relay is required")
	}
	var network, payload, status string
	if err := s.pool.QueryRow(ctx, `SELECT w.network, b.signed_payload, b.status FROM wallet_broadcasts b
		JOIN wallets w ON w.id=b.wallet_id WHERE b.id=$1 AND b.user_id=$2`, broadcastID, userID).Scan(&network, &payload, &status); err != nil {
		return domain.WalletBroadcast{}, domain.NewError("not_found", "Broadcast transaction not found")
	}
	if status != "failed" && status != "dropped" && status != "reorged" {
		return domain.WalletBroadcast{}, domain.NewError("invalid_state", "Only failed, dropped, or reorged transactions can be rebroadcast")
	}
	result, err := s.chain.Broadcast(ctx, network, payload, broadcastID+":retry:"+uuid.NewString())
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET status='failed', failure_reason='provider_unavailable', updated_at=now() WHERE id=$1`, broadcastID)
		return domain.WalletBroadcast{}, domain.NewError("provider_unavailable", "Blockchain relay rejected or could not reach the signed transaction")
	}
	if _, err := s.pool.Exec(ctx, `UPDATE wallet_broadcasts SET status='broadcast', transaction_hash=$2,
		provider_reference=$3, confirmations=0, failure_reason=NULL, updated_at=now() WHERE id=$1`, broadcastID, result.TransactionHash, result.ProviderReference); err != nil {
		return domain.WalletBroadcast{}, err
	}
	return s.byID(ctx, userID, broadcastID)
}

func (s *Service) List(ctx context.Context, userID string) ([]domain.WalletBroadcast, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, wallet_id, payload_hash, COALESCE(transaction_hash,''),
		status, confirmations, provider_reference, COALESCE(failure_reason,''), created_at FROM wallet_broadcasts WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, userID)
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
	return scanBroadcast(s.pool.QueryRow(ctx, `SELECT id, wallet_id, payload_hash, COALESCE(transaction_hash,''),
		status, confirmations, provider_reference, COALESCE(failure_reason,''), created_at FROM wallet_broadcasts WHERE user_id=$1 AND payload_hash=$2`, userID, hash))
}

func (s *Service) byID(ctx context.Context, userID, id string) (domain.WalletBroadcast, error) {
	return scanBroadcast(s.pool.QueryRow(ctx, `SELECT id, wallet_id, payload_hash, COALESCE(transaction_hash,''),
		status, confirmations, provider_reference, COALESCE(failure_reason,''), created_at FROM wallet_broadcasts WHERE user_id=$1 AND id=$2`, userID, id))
}

func scanBroadcast(row interface{ Scan(...any) error }) (domain.WalletBroadcast, error) {
	var item domain.WalletBroadcast
	var created time.Time
	err := row.Scan(&item.ID, &item.WalletID, &item.PayloadHash, &item.TransactionHash,
		&item.Status, &item.Confirmations, &item.ProviderReference, &item.FailureReason, &created)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	return item, err
}

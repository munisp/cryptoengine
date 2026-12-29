package banking

import (
	"context"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

// CreatePayout deliberately reuses the bank push-transfer saga. Reservations,
// provider initiation, settlement, returns, and idempotency therefore stay on
// one accounting path instead of diverging in a payout-specific state machine.
func (s *Service) CreatePayout(ctx context.Context, userID string, input domain.PayoutRequest) (domain.BankTransfer, error) {
	return s.CreateTransfer(ctx, userID, domain.BankTransferRequest{
		BankAccountID: input.BankAccountID, Rail: input.Rail, Direction: "push",
		CounterpartyName: input.CounterpartyName, CounterpartyAccountRef: input.CounterpartyAccountRef,
		AmountMinor: input.AmountMinor, IdempotencyKey: input.IdempotencyKey, EarlyAvailable: false,
	})
}

func (s *Service) Payouts(ctx context.Context, userID string) ([]domain.BankTransfer, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, bank_account_id, rail, direction, counterparty_name,
		amount_minor::text, status, provider_reference, COALESCE(failure_code,''), early_available,
		provider_mode, created_at, updated_at FROM bank_transfers
		WHERE user_id=$1 AND direction='push' ORDER BY created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.BankTransfer{}
	for rows.Next() {
		item, err := scanTransfer(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

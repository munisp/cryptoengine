package cards

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Service) ActivateCard(ctx context.Context, cardID, eventID string) error {
	if cardID == "" || eventID == "" {
		return domain.NewError("validation", "Card and provider event IDs are required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var inserted bool
	if err := tx.QueryRow(ctx, `INSERT INTO provider_events(provider, event_id, event_type, payload_hash)
		VALUES($1,$2,'card.activated',$3) ON CONFLICT DO NOTHING RETURNING true`, s.issuer.Name(), eventID, cardID).Scan(&inserted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	command, err := tx.Exec(ctx, `UPDATE cards SET status='active', updated_at=now() WHERE id=$1 AND kind='physical' AND status='ordered'`, cardID)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return domain.NewError("conflict", "Physical card is not awaiting activation")
	}
	if _, err := tx.Exec(ctx, `UPDATE workflow_instances SET status='completed', updated_at=now() WHERE aggregate_id=$1`, cardID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_events SET processed_at=now() WHERE provider=$1 AND event_id=$2`, s.issuer.Name(), eventID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

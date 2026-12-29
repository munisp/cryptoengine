package exchange

import (
	"context"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Service) settleDatedFutures(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT id,user_id FROM derivative_positions
		WHERE status='open' AND instrument_type='dated_future' AND expiry_at<=now() ORDER BY expiry_at LIMIT 100`)
	if err != nil {
		return err
	}
	type future struct{ id, userID string }
	items := []future{}
	for rows.Next() {
		var item future
		if err := rows.Scan(&item.id, &item.userID); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	rows.Close()
	for _, item := range items {
		position, err := s.CloseDerivative(ctx, item.userID, item.id, false)
		if err != nil {
			return err
		}
		if position.Status == "closed" {
			if _, err := s.pool.Exec(ctx, `UPDATE derivative_positions SET status='expired' WHERE id=$1 AND status='closed'`, item.id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) markPortfolioRisk(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT user_id FROM portfolio_margin_accounts WHERE enabled=true`)
	if err != nil {
		return err
	}
	userIDs := []string{}
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			rows.Close()
			return err
		}
		userIDs = append(userIDs, userID)
	}
	rows.Close()
	for _, userID := range userIDs {
		for range 100 {
			snapshot, err := s.PortfolioMargin(ctx, userID)
			if err != nil {
				return err
			}
			if snapshot.MaintenanceHealthy {
				break
			}
			var positionID string
			if err := s.pool.QueryRow(ctx, `SELECT id FROM derivative_positions WHERE user_id=$1 AND status='open'
				ORDER BY maintenance_minor DESC,opened_at LIMIT 1`, userID).Scan(&positionID); err != nil {
				return domain.NewError("portfolio_margin", "Portfolio is below maintenance requirements without a liquidatable derivative position")
			}
			if _, err := s.CloseDerivative(ctx, userID, positionID, true); err != nil {
				return err
			}
		}
	}
	return nil
}

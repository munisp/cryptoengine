package exchange

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

const streamTicketTTL = 30 * time.Second

type StreamTicket struct {
	Ticket    string `json:"ticket"`
	ExpiresAt string `json:"expiresAt"`
}

func streamTokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *Service) IssueStreamTicket(ctx context.Context, userID, market string) (StreamTicket, error) {
	if _, _, err := marketParts(market); err != nil {
		return StreamTicket{}, err
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM market_ticks WHERE market=$1)`, market).Scan(&exists); err != nil {
		return StreamTicket{}, err
	}
	if !exists {
		return StreamTicket{}, domain.NewError("not_found", "Market not found")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return StreamTicket{}, err
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().UTC().Add(streamTicketTTL)
	_, _ = s.pool.Exec(ctx, `DELETE FROM exchange_stream_tickets WHERE expires_at<now()-interval '1 day'`)
	if _, err := s.pool.Exec(ctx, `INSERT INTO exchange_stream_tickets(id,user_id,market,token_hash,expires_at)
		VALUES($1,$2,$3,$4,$5)`, uuid.NewString(), userID, market, streamTokenHash(ticket), expires); err != nil {
		return StreamTicket{}, err
	}
	return StreamTicket{Ticket: ticket, ExpiresAt: expires.Format(time.RFC3339)}, nil
}

func (s *Service) ConsumeStreamTicket(ctx context.Context, market, ticket string) error {
	if ticket == "" || len(ticket) > 128 {
		return domain.NewError("stream_ticket_invalid", "Stream ticket is invalid or expired")
	}
	result, err := s.pool.Exec(ctx, `UPDATE exchange_stream_tickets SET consumed_at=now()
		WHERE token_hash=$1 AND market=$2 AND consumed_at IS NULL AND expires_at>now()`, streamTokenHash(ticket), market)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return domain.NewError("stream_ticket_invalid", "Stream ticket is invalid, expired, already used, or for another market")
	}
	return nil
}

func (s *Service) MarketSequence(ctx context.Context, market string) (int64, error) {
	var sequence int64
	if err := s.pool.QueryRow(ctx, `SELECT sequence FROM market_ticks WHERE market=$1`, market).Scan(&sequence); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, domain.NewError("not_found", "Market not found")
		}
		return 0, err
	}
	return sequence, nil
}

func (s *Service) StreamSnapshot(ctx context.Context, market string) (domain.MarketStreamSnapshot, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.MarketStreamSnapshot{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var item domain.Market
	var observed time.Time
	if err := tx.QueryRow(ctx, `SELECT market,base_asset,quote_asset,price_ticks::text,best_bid_ticks::text,best_ask_ticks::text,
		source,provider_mode,sequence,observed_at FROM market_ticks WHERE market=$1`, market).Scan(
		&item.ID, &item.BaseAsset, &item.QuoteAsset, &item.PriceTicks, &item.BestBidTicks, &item.BestAskTicks,
		&item.Source, &item.ProviderMode, &item.Sequence, &observed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.MarketStreamSnapshot{}, domain.NewError("not_found", "Market not found")
		}
		return domain.MarketStreamSnapshot{}, err
	}
	item.ObservedAt = observed.UTC().Format(time.RFC3339)
	book, err := s.orderBook(ctx, tx, market)
	if err != nil {
		return domain.MarketStreamSnapshot{}, err
	}
	trades, err := s.trades(ctx, tx, "", market)
	if err != nil {
		return domain.MarketStreamSnapshot{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.MarketStreamSnapshot{}, err
	}
	return domain.MarketStreamSnapshot{Type: "snapshot", MarketID: market, Sequence: item.Sequence, Market: item, Book: book, Trades: trades}, nil
}

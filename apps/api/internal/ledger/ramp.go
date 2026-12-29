package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type RampProviderEvent struct {
	EventID             string `json:"eventId"`
	ConversionID        string `json:"conversionId"`
	ProviderReference   string `json:"providerReference"`
	Outcome             string `json:"outcome"`
	SettlementReference string `json:"settlementReference"`
	FailureCode         string `json:"failureCode"`
}

func (s *Service) ApplyRampProviderEvent(ctx context.Context, input RampProviderEvent) (domain.Conversion, error) {
	if input.EventID == "" || input.ConversionID == "" || input.ProviderReference == "" || input.Outcome != "completed" && input.Outcome != "failed" {
		return domain.Conversion{}, domain.NewError("validation", "A valid ramp event, conversion, provider reference, and outcome are required")
	}
	input.SettlementReference = strings.TrimSpace(input.SettlementReference)
	if input.Outcome == "completed" && input.SettlementReference == "" {
		return domain.Conversion{}, domain.NewError("validation", "Completed ramp events require a settlement reference")
	}
	encoded, _ := json.Marshal(input)
	digest := sha256.Sum256(encoded)
	payloadHash := hex.EncodeToString(digest[:])
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Conversion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var conversionID, userID, quoteID, transactionID, currentStatus, provider, providerReference, providerMode string
	if err := tx.QueryRow(ctx, `SELECT id,user_id,quote_id,ledger_transaction_id,status,provider,provider_reference,provider_mode
		FROM conversions WHERE id=$1 FOR UPDATE`, input.ConversionID).Scan(&conversionID, &userID, &quoteID, &transactionID,
		&currentStatus, &provider, &providerReference, &providerMode); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Conversion{}, domain.NewError("not_found", "Conversion not found")
		}
		return domain.Conversion{}, err
	}
	if providerReference != input.ProviderReference {
		return domain.Conversion{}, domain.NewError("provider_mismatch", "Ramp provider reference does not match the conversion")
	}
	var eventHash string
	if err := tx.QueryRow(ctx, `INSERT INTO provider_events(provider,event_id,event_type,payload_hash)
		VALUES($1,$2,'ramp.conversion',$3) ON CONFLICT(provider,event_id) DO NOTHING RETURNING payload_hash`, provider, input.EventID, payloadHash).Scan(&eventHash); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Conversion{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT payload_hash FROM provider_events WHERE provider=$1 AND event_id=$2`, provider, input.EventID).Scan(&eventHash); err != nil {
			return domain.Conversion{}, err
		}
		if eventHash != payloadHash {
			return domain.Conversion{}, domain.NewError("idempotency_conflict", "Ramp event ID was reused with different evidence")
		}
		return s.conversionByID(ctx, conversionID)
	}
	if currentStatus != "pending" {
		if currentStatus == input.Outcome {
			_, _ = tx.Exec(ctx, `UPDATE provider_events SET processed_at=now() WHERE provider=$1 AND event_id=$2`, provider, input.EventID)
			if err := tx.Commit(ctx); err != nil {
				return domain.Conversion{}, err
			}
			return s.conversionByID(ctx, conversionID)
		}
		return domain.Conversion{}, domain.NewError("conflict", "Conversion has already reached a different terminal state")
	}
	quote, err := s.quoteByIDTx(ctx, tx, userID, quoteID, true)
	if err != nil {
		return domain.Conversion{}, err
	}
	if providerMode == "live" && strings.HasPrefix(strings.ToLower(input.SettlementReference), "simulated:") {
		return domain.Conversion{}, domain.NewError("invalid_settlement", "Live ramp completion cannot use a simulated settlement reference")
	}
	var ledgerStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM ledger_transactions WHERE id=$1 FOR UPDATE`, transactionID).Scan(&ledgerStatus); err != nil {
		return domain.Conversion{}, err
	}
	if ledgerStatus != "pending" {
		return domain.Conversion{}, domain.NewError("conflict", "Conversion ledger transaction is not pending")
	}
	if input.Outcome == "completed" {
		if _, err := tx.Exec(ctx, `UPDATE ledger_transactions SET status='posted' WHERE id=$1 AND status='pending'`, transactionID); err != nil {
			return domain.Conversion{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE conversions SET status='completed',settlement_reference=$2 WHERE id=$1 AND status='pending'`, conversionID, input.SettlementReference); err != nil {
			return domain.Conversion{}, err
		}
		if err := insertOutbox(ctx, tx, "ledger.posted", transactionID, map[string]string{"conversionId": conversionID, "transactionId": transactionID}); err != nil {
			return domain.Conversion{}, err
		}
	} else {
		entries, err := conversionEntries(ctx, tx, userID, quote)
		if err != nil {
			return domain.Conversion{}, err
		}
		for _, entry := range entries {
			direction := "debit"
			if entry.direction == "debit" {
				direction = "credit"
			}
			if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(transaction_id,account_id,direction,amount_minor)
				VALUES($1,$2,$3,$4)`, transactionID, entry.account, direction, entry.amount); err != nil {
				return domain.Conversion{}, err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE ledger_transactions SET status='reversed' WHERE id=$1 AND status='pending'`, transactionID); err != nil {
			return domain.Conversion{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE conversions SET status='failed' WHERE id=$1 AND status='pending'`, conversionID); err != nil {
			return domain.Conversion{}, err
		}
	}
	if err := insertOutbox(ctx, tx, "conversion."+input.Outcome, conversionID, map[string]any{"conversionId": conversionID, "providerEventId": input.EventID, "failureCode": input.FailureCode}); err != nil {
		return domain.Conversion{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_events SET processed_at=now() WHERE provider=$1 AND event_id=$2`, provider, input.EventID); err != nil {
		return domain.Conversion{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Conversion{}, err
	}
	return s.conversionByID(ctx, conversionID)
}

type conversionEntry struct {
	account, direction, amount string
}

func conversionEntries(ctx context.Context, tx pgx.Tx, userID string, quote domain.Quote) ([]conversionEntry, error) {
	cashID, err := accountID(ctx, tx, userID, "user_cash")
	if err != nil {
		return nil, err
	}
	fboID, err := accountID(ctx, tx, "", "fbo_settlement")
	if err != nil {
		return nil, err
	}
	revenueID, err := accountID(ctx, tx, "", "revenue_fees")
	if err != nil {
		return nil, err
	}
	vendorID, err := accountID(ctx, tx, "", "vendor_fee_payable")
	if err != nil {
		return nil, err
	}
	networkID, err := accountID(ctx, tx, "", "network_fee_payable")
	if err != nil {
		return nil, err
	}
	entries := []conversionEntry{{cashID, "debit", quote.FundingAmountMinor}, {fboID, "credit", quote.PayoutAmountMinor},
		{vendorID, "credit", quote.VendorFeeMinor}, {revenueID, "credit", quote.PlatformFeeMinor}, {networkID, "credit", quote.NetworkFeeMinor}}
	filtered := entries[:0]
	for _, entry := range entries {
		amount, err := strconv.ParseUint(entry.amount, 10, 64)
		if err != nil {
			return nil, domain.NewError("ledger_invariant", "Stored conversion entry amount is invalid")
		}
		if amount > 0 {
			filtered = append(filtered, entry)
		}
	}
	return filtered, nil
}

func (s *Service) conversionByID(ctx context.Context, id string) (domain.Conversion, error) {
	var conversion domain.Conversion
	var created time.Time
	err := s.pool.QueryRow(ctx, `SELECT id,quote_id,status,destination_address,provider_reference,settlement_reference,
		provider_mode,provider,routing_strategy,created_at FROM conversions WHERE id=$1`, id).Scan(&conversion.ID, &conversion.QuoteID,
		&conversion.Status, &conversion.DestinationAddress, &conversion.ProviderReference, &conversion.SettlementReference,
		&conversion.ProviderMode, &conversion.Provider, &conversion.RoutingStrategy, &created)
	conversion.CreatedAt = created.UTC().Format(time.RFC3339)
	return conversion, err
}

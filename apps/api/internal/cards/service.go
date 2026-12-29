package cards

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

type Service struct {
	pool   *pgxpool.Pool
	issuer adapters.CardPort
}

func NewService(pool *pgxpool.Pool, issuer adapters.CardPort) *Service {
	return &Service{pool: pool, issuer: issuer}
}

func (s *Service) List(ctx context.Context, userID string) ([]domain.Card, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, network, status, last4, spend_limit_minor::text,
		daily_limit_minor::text, atm_enabled, online_enabled, international_enabled, provider_reference,
		provider_mode, created_at FROM cards WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.Card{}
	for rows.Next() {
		var item domain.Card
		var created time.Time
		if err := rows.Scan(&item.ID, &item.Kind, &item.Network, &item.Status, &item.Last4,
			&item.SpendLimitMinor, &item.DailyLimitMinor, &item.ATMEnabled, &item.OnlineEnabled,
			&item.InternationalEnabled, &item.ProviderReference, &item.ProviderMode, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) Issue(ctx context.Context, userID string, input domain.CardRequest) (domain.Card, error) {
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 {
		return domain.Card{}, domain.NewError("validation", "Idempotency key must contain 12–128 characters")
	}
	if existing, err := s.List(ctx, userID); err == nil {
		for _, card := range existing {
			var key string
			if err := s.pool.QueryRow(ctx, `SELECT idempotency_key FROM cards WHERE id=$1`, card.ID).Scan(&key); err == nil && key == input.IdempotencyKey {
				spend, _ := strconv.ParseUint(card.SpendLimitMinor, 10, 64)
				daily, _ := strconv.ParseUint(card.DailyLimitMinor, 10, 64)
				if card.Kind != input.Kind || card.Network != input.Network || spend != input.SpendLimitMinor || daily != input.DailyLimitMinor {
					return domain.Card{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different card instructions")
				}
				return card, nil
			}
		}
	}
	if input.Kind != "virtual" && input.Kind != "physical" {
		return domain.Card{}, domain.NewError("validation", "Card kind must be virtual or physical")
	}
	if input.Network != "mastercard" && input.Network != "visa" {
		return domain.Card{}, domain.NewError("validation", "Card network must be Mastercard or Visa")
	}
	if input.SpendLimitMinor < 100 || input.SpendLimitMinor > 1_000_000 || input.DailyLimitMinor < input.SpendLimitMinor || input.DailyLimitMinor > 5_000_000 {
		return domain.Card{}, domain.NewError("validation", "Card limits must be between 100 and 5,000,000 minor units; daily limit cannot be below the transaction limit")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Card{}, err
	}
	if err := ledger.RequireApprovedCustomerTx(ctx, tx, userID); err != nil {
		_ = tx.Rollback(ctx)
		return domain.Card{}, err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM cards WHERE user_id=$1 AND status<>'cancelled'`, userID).Scan(&count); err != nil {
		_ = tx.Rollback(ctx)
		return domain.Card{}, err
	}
	if count >= 5 {
		_ = tx.Rollback(ctx)
		return domain.Card{}, domain.NewError("card_limit", "A maximum of five active cards is allowed")
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Card{}, err
	}
	cardID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("anytime:card:"+userID+":"+input.IdempotencyKey)).String()
	providerReference, last4, err := s.issuer.IssueCard(ctx, cardID, input)
	if err != nil {
		return domain.Card{}, domain.NewError("provider_unavailable", "Card issuer could not create the card")
	}
	status := "active"
	if input.Kind == "physical" {
		status = "ordered"
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO cards(id, user_id, kind, network, status, last4,
		spend_limit_minor, daily_limit_minor, atm_enabled, online_enabled, international_enabled,
		provider_reference, provider_mode, idempotency_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,true,true,false,$9,$10,$11)`,
		cardID, userID, input.Kind, input.Network, status, last4, input.SpendLimitMinor,
		input.DailyLimitMinor, providerReference, s.issuer.Mode(), input.IdempotencyKey)
	if err != nil {
		return domain.Card{}, err
	}
	_, _ = s.pool.Exec(ctx, `INSERT INTO workflow_instances(id, workflow_id, kind, aggregate_id, status, input)
		VALUES($1,$2,'CardOrderWorkflow',$1,$3,$4)`, cardID, "card-order-"+cardID, map[string]any{"cardId": cardID, "kind": input.Kind}, func() string {
		if status == "active" {
			return "completed"
		}
		return "waiting"
	}())
	items, err := s.List(ctx, userID)
	if err != nil || len(items) == 0 {
		return domain.Card{}, domain.NewError("provider_unavailable", "Card could not be read after issuing")
	}
	for _, item := range items {
		if item.ID == cardID {
			return item, nil
		}
	}
	return domain.Card{}, domain.NewError("not_found", "Card not found")
}

func (s *Service) UpdateControls(ctx context.Context, userID, cardID string, input domain.CardControls) (domain.Card, error) {
	if input.Status != "active" && input.Status != "frozen" && input.Status != "cancelled" {
		return domain.Card{}, domain.NewError("validation", "Card status must be active, frozen, or cancelled")
	}
	if input.SpendLimitMinor < 100 || input.DailyLimitMinor < input.SpendLimitMinor || input.DailyLimitMinor > 5_000_000 {
		return domain.Card{}, domain.NewError("validation", "Invalid card spending limits")
	}
	var providerReference string
	if err := s.pool.QueryRow(ctx, `SELECT provider_reference FROM cards WHERE id=$1 AND user_id=$2`, cardID, userID).Scan(&providerReference); err != nil {
		return domain.Card{}, domain.NewError("not_found", "Card not found")
	}
	if err := s.issuer.UpdateControls(ctx, providerReference, input); err != nil {
		return domain.Card{}, domain.NewError("provider_unavailable", "Card controls could not be updated at the issuer")
	}
	_, err := s.pool.Exec(ctx, `UPDATE cards SET status=$3, spend_limit_minor=$4, daily_limit_minor=$5,
		atm_enabled=$6, online_enabled=$7, international_enabled=$8, updated_at=now() WHERE id=$1 AND user_id=$2`,
		cardID, userID, input.Status, input.SpendLimitMinor, input.DailyLimitMinor,
		input.ATMEnabled, input.OnlineEnabled, input.InternationalEnabled)
	if err != nil {
		return domain.Card{}, err
	}
	items, err := s.List(ctx, userID)
	if err != nil {
		return domain.Card{}, err
	}
	for _, item := range items {
		if item.ID == cardID {
			return item, nil
		}
	}
	return domain.Card{}, domain.NewError("not_found", "Card not found")
}

func (s *Service) Authorizations(ctx context.Context, userID string) ([]domain.CardAuthorization, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.card_id, a.merchant_name, a.merchant_category,
		a.amount_minor::text, a.status, COALESCE(a.decline_reason,''), a.provider_reference, a.created_at
		FROM card_authorizations a JOIN cards c ON c.id=a.card_id WHERE c.user_id=$1 ORDER BY a.created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.CardAuthorization{}
	for rows.Next() {
		var item domain.CardAuthorization
		var created time.Time
		if err := rows.Scan(&item.ID, &item.CardID, &item.MerchantName, &item.MerchantCategory,
			&item.AmountMinor, &item.Status, &item.DeclineReason, &item.ProviderReference, &created); err != nil {
			return nil, err
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) Authorize(ctx context.Context, userID, cardID string, input domain.CardAuthorizationRequest) (domain.CardAuthorization, error) {
	if len(input.IdempotencyKey) < 12 || len(input.IdempotencyKey) > 128 || strings.TrimSpace(input.MerchantName) == "" || len(input.MerchantCategory) != 4 {
		return domain.CardAuthorization{}, domain.NewError("validation", "Merchant, four-digit category, and valid idempotency key are required")
	}
	if err := ledger.ValidateAmount(input.AmountMinor, 5_000_000); err != nil {
		return domain.CardAuthorization{}, err
	}
	if existing, err := s.authorizationByKey(ctx, cardID, input.IdempotencyKey); err == nil {
		existingAmount, _ := strconv.ParseUint(existing.AmountMinor, 10, 64)
		if existing.MerchantName != strings.TrimSpace(input.MerchantName) || existing.MerchantCategory != input.MerchantCategory || existingAmount != input.AmountMinor {
			return domain.CardAuthorization{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different authorization instructions")
		}
		return existing, nil
	}
	authID := uuid.NewString()
	amount := strconv.FormatUint(input.AmountMinor, 10)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.CardAuthorization{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var status, providerReference, providerMode, spendText, dailyText string
	var atm, online, international bool
	err = tx.QueryRow(ctx, `SELECT status, provider_reference, provider_mode, spend_limit_minor::text, daily_limit_minor::text,
		atm_enabled, online_enabled, international_enabled FROM cards WHERE id=$1 AND user_id=$2 FOR UPDATE`, cardID, userID).
		Scan(&status, &providerReference, &providerMode, &spendText, &dailyText, &atm, &online, &international)
	if err != nil {
		return domain.CardAuthorization{}, domain.NewError("not_found", "Card not found")
	}
	spendLimit, _ := strconv.ParseUint(spendText, 10, 64)
	dailyLimit, _ := strconv.ParseUint(dailyText, 10, 64)
	decline := ""
	switch {
	case status != "active":
		decline = "card_not_active"
	case input.ATM && !atm:
		decline = "atm_disabled"
	case input.Online && !online:
		decline = "online_disabled"
	case input.International && !international:
		decline = "international_disabled"
	case input.AmountMinor > spendLimit:
		decline = "transaction_limit_exceeded"
	}
	if decline == "" {
		var dailyText string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(amount_minor),0)::text FROM card_authorizations
			WHERE card_id=$1 AND status IN ('approved','cleared') AND created_at > date_trunc('day',now())`, cardID).Scan(&dailyText); err != nil {
			return domain.CardAuthorization{}, err
		}
		dailySpent, _ := strconv.ParseUint(dailyText, 10, 64)
		if dailySpent+input.AmountMinor > dailyLimit {
			decline = "daily_limit_exceeded"
		}
	}
	providerAuthReference := "sandbox-auth-" + authID
	if providerMode == "live" {
		providerAuthReference = "issuer-auth-" + authID
	}
	var cashID, suspenseID string
	if decline == "" {
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
			return domain.CardAuthorization{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='card_suspense' FOR UPDATE`).Scan(&suspenseID); err != nil {
			return domain.CardAuthorization{}, err
		}
		balance, err := ledger.AccountBalanceTx(ctx, tx, cashID)
		if err != nil {
			return domain.CardAuthorization{}, err
		}
		if balance < input.AmountMinor {
			decline = "insufficient_funds"
		}
	}
	authStatus := "approved"
	if decline != "" {
		authStatus = "declined"
	}
	var ledgerID any
	if decline == "" {
		result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
			Reference: "card_auth:" + authID, IdempotencyKey: "card_auth:" + input.IdempotencyKey,
			Kind: "card_authorization_hold", Entries: []ledger.Entry{
				{AccountID: cashID, Direction: "debit", AmountMinor: amount},
				{AccountID: suspenseID, Direction: "credit", AmountMinor: amount},
			}, Metadata: map[string]string{"merchant": strings.TrimSpace(input.MerchantName), "category": input.MerchantCategory},
		})
		if err != nil {
			return domain.CardAuthorization{}, err
		}
		ledgerID = result.TransactionID
	}
	_, err = tx.Exec(ctx, `INSERT INTO card_authorizations(id, card_id, merchant_name, merchant_category,
		amount_minor, status, decline_reason, idempotency_key, ledger_transaction_id, provider_reference)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10)`, authID, cardID, strings.TrimSpace(input.MerchantName),
		input.MerchantCategory, amount, authStatus, decline, input.IdempotencyKey, ledgerID, providerAuthReference)
	if err != nil {
		return domain.CardAuthorization{}, err
	}
	if err := insertCardEvent(ctx, tx, "card.auth."+authStatus, authID, map[string]any{"authorizationId": authID, "cardId": cardID}); err != nil {
		return domain.CardAuthorization{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.CardAuthorization{}, err
	}
	return s.authorizationByKey(ctx, cardID, input.IdempotencyKey)
}

func (s *Service) authorizationByKey(ctx context.Context, cardID, key string) (domain.CardAuthorization, error) {
	var item domain.CardAuthorization
	var created time.Time
	err := s.pool.QueryRow(ctx, `SELECT id, card_id, merchant_name, merchant_category, amount_minor::text,
		status, COALESCE(decline_reason,''), provider_reference, created_at FROM card_authorizations
		WHERE card_id=$1 AND idempotency_key=$2`, cardID, key).Scan(&item.ID, &item.CardID, &item.MerchantName,
		&item.MerchantCategory, &item.AmountMinor, &item.Status, &item.DeclineReason, &item.ProviderReference, &created)
	item.CreatedAt = created.UTC().Format(time.RFC3339)
	return item, err
}

func (s *Service) FinalizeAuthorization(ctx context.Context, authorizationID, outcome string) error {
	if outcome != "cleared" && outcome != "reversed" && outcome != "expired" {
		return domain.NewError("validation", "Authorization outcome must be cleared, reversed, or expired")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var cardID, userID, amount, ledgerID, status string
	if err := tx.QueryRow(ctx, `SELECT a.card_id, c.user_id, a.amount_minor::text, a.ledger_transaction_id, a.status
		FROM card_authorizations a JOIN cards c ON c.id=a.card_id WHERE a.id=$1 FOR UPDATE`, authorizationID).
		Scan(&cardID, &userID, &amount, &ledgerID, &status); err != nil {
		return domain.NewError("not_found", "Authorization not found")
	}
	if status != "approved" {
		return domain.NewError("conflict", "Only approved authorizations can be finalized")
	}
	var suspenseID, cashID, fboID string
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='card_suspense' FOR UPDATE`).Scan(&suspenseID); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id IS NULL AND kind='fbo_settlement' FOR UPDATE`).Scan(&fboID); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id=$1 AND kind='user_cash' FOR UPDATE`, userID).Scan(&cashID); err != nil {
		return err
	}
	entries := []ledger.Entry{{AccountID: suspenseID, Direction: "debit", AmountMinor: amount}}
	if outcome == "cleared" {
		entries = append(entries, ledger.Entry{AccountID: fboID, Direction: "credit", AmountMinor: amount})
	} else {
		entries = append(entries, ledger.Entry{AccountID: cashID, Direction: "credit", AmountMinor: amount})
	}
	result, err := ledger.PostTx(ctx, tx, ledger.PostInput{
		Reference: "card_" + outcome + ":" + authorizationID, IdempotencyKey: "card_" + outcome + ":" + authorizationID,
		Kind: "card_authorization_" + outcome, Entries: entries,
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE card_authorizations SET status=$2, clearing_ledger_id=$3, updated_at=now() WHERE id=$1`, authorizationID, outcome, result.TransactionID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertCardEvent(ctx context.Context, tx pgx.Tx, eventType, aggregateID string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(id, event_type, aggregate_id, payload) VALUES($1,$2,$3,$4)`, uuid.NewString(), eventType, aggregateID, encoded)
	return err
}

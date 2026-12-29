package exchange

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

func optionPayoff(quantity, strike, mark uint64, optionType string) (*big.Int, error) {
	if optionType != "call" && optionType != "put" {
		return nil, domain.NewError("validation", "Option type must be call or put")
	}
	intrinsicPrice := uint64(0)
	if optionType == "call" && mark > strike {
		intrinsicPrice = mark - strike
	}
	if optionType == "put" && strike > mark {
		intrinsicPrice = strike - mark
	}
	return mulDiv(newBigUint(quantity), newBigUint(intrinsicPrice), newBigUint(costScale), false), nil
}

func (s *Service) OpenOption(ctx context.Context, userID string, input domain.OptionRequest) (domain.OptionPosition, error) {
	if err := s.featureEnabled(ctx, "exchange.options"); err != nil {
		return domain.OptionPosition{}, err
	}
	if _, _, err := marketParts(input.Market); err != nil {
		return domain.OptionPosition{}, err
	}
	if (input.OptionType != "call" && input.OptionType != "put") || input.QuantityAtomic == 0 || input.StrikePriceTicks == 0 || input.MaxPremiumMinor == 0 || len(input.IdempotencyKey) < 12 {
		return domain.OptionPosition{}, domain.NewError("validation", "Valid option instructions, premium limit, and idempotency key are required")
	}
	expiry, err := time.Parse(time.RFC3339, input.ExpiryAt)
	if err != nil || !expiry.After(time.Now().UTC()) || expiry.After(time.Now().UTC().Add(366*24*time.Hour)) {
		return domain.OptionPosition{}, domain.NewError("validation", "Option expiry must be a future RFC3339 timestamp within 366 days")
	}
	hash, err := requestHash(input)
	if err != nil {
		return domain.OptionPosition{}, err
	}
	var existing string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM option_positions WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); err == nil {
		return s.replayOption(ctx, userID, existing, hash)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.OptionPosition{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.OptionPosition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	mark, err := s.markPriceTx(ctx, tx, input.Market)
	if err != nil {
		return domain.OptionPosition{}, err
	}
	intrinsic, err := optionPayoff(input.QuantityAtomic, input.StrikePriceTicks, mark, input.OptionType)
	if err != nil {
		return domain.OptionPosition{}, err
	}
	strikeNotional, err := quoteValue(input.QuantityAtomic, input.StrikePriceTicks)
	if err != nil {
		return domain.OptionPosition{}, err
	}
	seconds := uint64(expiry.Sub(time.Now().UTC()).Seconds())
	days := (seconds + 86399) / 86400
	if days == 0 {
		days = 1
	}
	timeValue := mulDiv(strikeNotional, newBigUint(200*days), newBigUint(10_000*365), true)
	premium := new(big.Int).Add(intrinsic, timeValue)
	if !premium.IsUint64() || premium.Sign() == 0 {
		return domain.OptionPosition{}, domain.NewError("validation", "Option premium exceeds exact integer limits")
	}
	if premium.Uint64() > input.MaxPremiumMinor {
		return domain.OptionPosition{}, domain.NewError("premium_limit", "Quoted premium exceeds the maximum accepted premium")
	}
	id := uuid.NewString()
	if err := s.reserveTx(ctx, tx, userID, "USD", "option-premium:"+id, premium.Uint64()); err != nil {
		return domain.OptionPosition{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO option_positions(id,user_id,market,option_type,quantity_atomic,strike_price_ticks,premium_minor,expiry_at,idempotency_key,request_hash)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, userID, input.Market, input.OptionType, uintString(input.QuantityAtomic),
		uintString(input.StrikePriceTicks), premium.String(), expiry, input.IdempotencyKey, hash); err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM option_positions WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); lookupErr != nil {
				return domain.OptionPosition{}, err
			}
			return s.replayOption(ctx, userID, existing, hash)
		}
		return domain.OptionPosition{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.OptionPosition{}, err
	}
	return s.optionByID(ctx, userID, id)
}

func (s *Service) replayOption(ctx context.Context, userID, id, hash string) (domain.OptionPosition, error) {
	var stored string
	if err := s.pool.QueryRow(ctx, `SELECT request_hash FROM option_positions WHERE id=$1 AND user_id=$2`, id, userID).Scan(&stored); err != nil {
		return domain.OptionPosition{}, err
	}
	if stored != hash {
		return domain.OptionPosition{}, domain.NewError("idempotency_conflict", "Option idempotency key was used with different instructions")
	}
	return s.optionByID(ctx, userID, id)
}

func (s *Service) optionByID(ctx context.Context, userID, id string) (domain.OptionPosition, error) {
	var item domain.OptionPosition
	var quantity, strike string
	var expiry, opened time.Time
	err := s.pool.QueryRow(ctx, `SELECT o.id,o.market,o.option_type,o.quantity_atomic::text,o.strike_price_ticks::text,m.price_ticks::text,
		o.premium_minor::text,o.payoff_minor::text,o.expiry_at,o.status,o.opened_at FROM option_positions o JOIN market_ticks m ON m.market=o.market
		WHERE o.id=$1 AND o.user_id=$2`, id, userID).Scan(&item.ID, &item.Market, &item.OptionType, &quantity, &strike,
		&item.MarkPriceTicks, &item.PremiumMinor, &item.SettledPayoffMinor, &expiry, &item.Status, &opened)
	if err != nil {
		return item, domain.NewError("not_found", "Option position not found")
	}
	quantityValue, _ := strconvParseUint(quantity)
	strikeValue, _ := strconvParseUint(strike)
	markValue, _ := strconvParseUint(item.MarkPriceTicks)
	payoff, err := optionPayoff(quantityValue, strikeValue, markValue, item.OptionType)
	if err != nil {
		return item, err
	}
	item.QuantityAtomic, item.StrikePriceTicks, item.CurrentPayoffMinor = quantity, strike, payoff.String()
	item.ExpiryAt, item.OpenedAt = expiry.UTC().Format(time.RFC3339), opened.UTC().Format(time.RFC3339)
	return item, nil
}

func (s *Service) Options(ctx context.Context, userID string) ([]domain.OptionPosition, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM option_positions WHERE user_id=$1 ORDER BY opened_at DESC LIMIT 100`, userID)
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
	items := []domain.OptionPosition{}
	for _, id := range ids {
		item, err := s.optionByID(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) SettleOptions(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,user_id FROM option_positions WHERE status='open' AND expiry_at<=now() ORDER BY expiry_at LIMIT 100`)
	if err != nil {
		return 0, err
	}
	type option struct{ id, userID string }
	items := []option{}
	for rows.Next() {
		var item option
		if err := rows.Scan(&item.id, &item.userID); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, item)
	}
	rows.Close()
	settled := 0
	for _, item := range items {
		if err := s.settleOption(ctx, item.userID, item.id); err != nil {
			return settled, err
		}
		settled++
	}
	return settled, nil
}

func (s *Service) settleOption(ctx context.Context, userID, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var market, optionType, quantityText, strikeText, premiumText string
	if err := tx.QueryRow(ctx, `SELECT market,option_type,quantity_atomic::text,strike_price_ticks::text,premium_minor::text
		FROM option_positions WHERE id=$1 AND user_id=$2 AND status='open' AND expiry_at<=now() FOR UPDATE`, id, userID).
		Scan(&market, &optionType, &quantityText, &strikeText, &premiumText); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	mark, err := s.markPriceTx(ctx, tx, market)
	if err != nil {
		return err
	}
	quantity, _ := strconvParseUint(quantityText)
	strike, _ := strconvParseUint(strikeText)
	premium, _ := strconvParseUint(premiumText)
	payoff, err := optionPayoff(quantity, strike, mark, optionType)
	if err != nil || !payoff.IsUint64() {
		return domain.NewError("risk_limit", "Option payoff exceeds exact integer limits")
	}
	suspense, _ := s.accountTx(ctx, tx, "", "exchange_suspense", "USD")
	insurance, _ := s.accountTx(ctx, tx, "", "insurance_fund", "USD")
	cash, _ := s.accountTx(ctx, tx, userID, "user_cash", "USD")
	entries := []ledger.Entry{{AccountID: suspense, Direction: "debit", AmountMinor: premiumText},
		{AccountID: insurance, Direction: "credit", AmountMinor: premiumText}}
	if payoff.Sign() > 0 {
		available, err := s.availableTx(ctx, tx, insurance)
		if err != nil || available+premium < payoff.Uint64() {
			return domain.NewError("insurance_exhausted", "Insurance fund cannot cover the option settlement")
		}
		entries = append(entries, ledger.Entry{AccountID: insurance, Direction: "debit", AmountMinor: payoff.String()},
			ledger.Entry{AccountID: cash, Direction: "credit", AmountMinor: payoff.String()})
	}
	if err := s.postTx(ctx, tx, "option-settlement:"+id, "exchange:option-settlement:"+id, "option_settlement", entries...); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE option_positions SET status='expired',payoff_minor=$2,closed_at=now() WHERE id=$1`, id, payoff.String()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

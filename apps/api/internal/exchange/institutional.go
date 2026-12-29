package exchange

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

const secondsPerYear = 365 * 24 * 60 * 60

func (s *Service) markPriceTx(ctx context.Context, tx pgx.Tx, market string) (uint64, error) {
	var text string
	if err := tx.QueryRow(ctx, `SELECT price_ticks::text FROM market_ticks WHERE market=$1`, market).Scan(&text); err != nil {
		return 0, err
	}
	return strconvParseUint(text)
}

func quoteValue(quantity, price uint64) (*big.Int, error) {
	result := mulDiv(new(big.Int).SetUint64(quantity), new(big.Int).SetUint64(price), new(big.Int).SetUint64(costScale), false)
	if !result.IsUint64() {
		return nil, domain.NewError("validation", "Position value exceeds the supported range")
	}
	return result, nil
}

func signedPNL(quantity, entry, mark uint64, side string) (*big.Int, error) {
	entryValue, err := quoteValue(quantity, entry)
	if err != nil {
		return nil, err
	}
	markValue, err := quoteValue(quantity, mark)
	if err != nil {
		return nil, err
	}
	if side == "long" {
		return new(big.Int).Sub(markValue, entryValue), nil
	}
	return new(big.Int).Sub(entryValue, markValue), nil
}

func (s *Service) OpenDerivative(ctx context.Context, userID string, input domain.DerivativeRequest) (domain.DerivativePosition, error) {
	if err := s.featureEnabled(ctx, "exchange.derivatives"); err != nil {
		return domain.DerivativePosition{}, err
	}
	if _, _, err := marketParts(input.Market); err != nil {
		return domain.DerivativePosition{}, err
	}
	if input.InstrumentType == "" {
		input.InstrumentType = "perpetual"
	}
	var expiry any
	if input.InstrumentType == "dated_future" {
		parsed, parseErr := time.Parse(time.RFC3339, input.ExpiryAt)
		if parseErr != nil || !parsed.After(time.Now().UTC()) || parsed.After(time.Now().UTC().Add(366*24*time.Hour)) {
			return domain.DerivativePosition{}, domain.NewError("validation", "Dated futures require a future RFC3339 expiry within 366 days")
		}
		expiry = parsed
	} else if input.InstrumentType != "perpetual" {
		return domain.DerivativePosition{}, domain.NewError("validation", "Instrument type must be perpetual or dated_future")
	}
	if (input.Side != "long" && input.Side != "short") || input.QuantityAtomic == 0 || input.Leverage < 1 || input.Leverage > 20 || len(input.IdempotencyKey) < 12 {
		return domain.DerivativePosition{}, domain.NewError("validation", "Valid side, quantity, leverage 1–20, and idempotency key are required")
	}
	var existing string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM derivative_positions WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); err == nil {
		return s.replayDerivative(ctx, userID, existing, input)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.DerivativePosition{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	mark, err := s.markPriceTx(ctx, tx, input.Market)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	notional, err := quoteCost(input.QuantityAtomic, mark, false)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	// Initial margin rounds up from the exact quantity × price ÷ leverage
	// expression so integer truncation never creates leverage above the cap.
	marginValue := mulDiv(new(big.Int).SetUint64(input.QuantityAtomic), new(big.Int).SetUint64(mark),
		new(big.Int).SetUint64(costScale*uint64(input.Leverage)), true)
	if !marginValue.IsUint64() || marginValue.Sign() == 0 {
		return domain.DerivativePosition{}, domain.NewError("validation", "Position is below the minimum margin unit or exceeds the supported range")
	}
	margin := marginValue.Uint64()
	maintenance, _ := feeFor(notional, 100)
	id := uuid.NewString()
	if err = s.requirePortfolioCapacityTx(ctx, tx, userID, margin); err != nil {
		return domain.DerivativePosition{}, err
	}
	if err = s.reserveTx(ctx, tx, userID, "USD", "derivative:"+id, margin); err != nil {
		return domain.DerivativePosition{}, err
	}
	leverageBPS := uint64(10_000 / input.Leverage)
	var liquidation uint64
	if input.Side == "long" {
		factor := uint64(10_000) - leverageBPS + 100
		liquidation = mark * factor / 10_000
	} else {
		factor := uint64(10_000) + leverageBPS - 100
		liquidation = mark * factor / 10_000
	}
	if liquidation == 0 {
		return domain.DerivativePosition{}, domain.NewError("validation", "Liquidation price underflow; increase position leverage safely")
	}
	_, err = tx.Exec(ctx, `INSERT INTO derivative_positions(id,user_id,market,side,leverage,quantity_atomic,entry_price_ticks,margin_minor,maintenance_minor,liquidation_price_ticks,idempotency_key,instrument_type,expiry_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, userID, input.Market, input.Side, input.Leverage,
		uintString(input.QuantityAtomic), uintString(mark), uintString(margin), uintString(maintenance), uintString(liquidation), input.IdempotencyKey, input.InstrumentType, expiry)
	if err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM derivative_positions WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); lookupErr != nil {
				return domain.DerivativePosition{}, err
			}
			return s.replayDerivative(ctx, userID, existing, input)
		}
		return domain.DerivativePosition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.DerivativePosition{}, err
	}
	return s.derivativeByID(ctx, userID, id)
}

func (s *Service) replayDerivative(ctx context.Context, userID, id string, input domain.DerivativeRequest) (domain.DerivativePosition, error) {
	item, err := s.derivativeByID(ctx, userID, id)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	instrument := input.InstrumentType
	if instrument == "" {
		instrument = "perpetual"
	}
	if item.Market != input.Market || item.Side != input.Side || item.QuantityAtomic != uintString(input.QuantityAtomic) || item.Leverage != input.Leverage ||
		item.InstrumentType != instrument || item.ExpiryAt != input.ExpiryAt && instrument == "dated_future" {
		return domain.DerivativePosition{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different derivative instructions")
	}
	return item, nil
}

func (s *Service) derivativeByID(ctx context.Context, userID, id string) (domain.DerivativePosition, error) {
	var item domain.DerivativePosition
	var opened time.Time
	var expiry *time.Time
	var quantityText, entryText string
	err := s.pool.QueryRow(ctx, `SELECT p.id,p.market,p.side,p.leverage,p.quantity_atomic::text,p.entry_price_ticks::text,m.price_ticks::text,
		p.margin_minor::text,p.maintenance_minor::text,p.liquidation_price_ticks::text,p.status,p.instrument_type,p.expiry_at,p.opened_at
		FROM derivative_positions p JOIN market_ticks m ON m.market=p.market WHERE p.id=$1 AND p.user_id=$2`, id, userID).
		Scan(&item.ID, &item.Market, &item.Side, &item.Leverage, &quantityText, &entryText, &item.MarkPriceTicks,
			&item.MarginMinor, &item.MaintenanceMinor, &item.LiquidationPriceTicks, &item.Status, &item.InstrumentType, &expiry, &opened)
	if err != nil {
		return item, domain.NewError("not_found", "Derivative position not found")
	}
	quantity, _ := strconvParseUint(quantityText)
	entry, _ := strconvParseUint(entryText)
	mark, _ := strconvParseUint(item.MarkPriceTicks)
	pnl, err := signedPNL(quantity, entry, mark, item.Side)
	if err != nil {
		return item, err
	}
	item.QuantityAtomic, item.EntryPriceTicks, item.UnrealizedPnlMinor = quantityText, entryText, pnl.String()
	if expiry != nil {
		item.ExpiryAt = expiry.UTC().Format(time.RFC3339)
	}
	item.OpenedAt = opened.UTC().Format(time.RFC3339)
	return item, nil
}

func (s *Service) Derivatives(ctx context.Context, userID string) ([]domain.DerivativePosition, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM derivative_positions WHERE user_id=$1 ORDER BY opened_at DESC LIMIT 100`, userID)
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
	items := []domain.DerivativePosition{}
	for _, id := range ids {
		item, err := s.derivativeByID(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) CloseDerivative(ctx context.Context, userID, id string, liquidate bool) (domain.DerivativePosition, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var market, side string
	var quantityText, entryText, marginText string
	err = tx.QueryRow(ctx, `SELECT market,side,quantity_atomic::text,entry_price_ticks::text,margin_minor::text FROM derivative_positions
		WHERE id=$1 AND user_id=$2 AND status='open' FOR UPDATE`, id, userID).Scan(&market, &side, &quantityText, &entryText, &marginText)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DerivativePosition{}, domain.NewError("conflict", "Open derivative position not found")
	}
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	mark, err := s.markPriceTx(ctx, tx, market)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	quantity, _ := strconvParseUint(quantityText)
	entry, _ := strconvParseUint(entryText)
	margin, _ := strconvParseUint(marginText)
	pnl, err := signedPNL(quantity, entry, mark, side)
	if err != nil {
		return domain.DerivativePosition{}, err
	}
	if err = s.settlePNLTx(ctx, tx, userID, "derivative-close:"+id, margin, pnl); err != nil {
		return domain.DerivativePosition{}, err
	}
	status := "closed"
	if liquidate {
		status = "liquidated"
	}
	if _, err = tx.Exec(ctx, `UPDATE derivative_positions SET status=$2,realized_pnl_minor=$3,closed_at=now() WHERE id=$1`, id, status, pnl.String()); err != nil {
		return domain.DerivativePosition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.DerivativePosition{}, err
	}
	return s.derivativeByID(ctx, userID, id)
}

func (s *Service) settlePNLTx(ctx context.Context, tx pgx.Tx, userID, reference string, margin uint64, pnl *big.Int) error {
	suspense, err := s.accountTx(ctx, tx, "", "exchange_suspense", "USD")
	if err != nil {
		return err
	}
	cash, err := s.accountTx(ctx, tx, userID, "user_cash", "USD")
	if err != nil {
		return err
	}
	insurance, err := s.accountTx(ctx, tx, "", "insurance_fund", "USD")
	if err != nil {
		return err
	}
	entries := []ledger.Entry{{AccountID: suspense, Direction: "debit", AmountMinor: uintString(margin)}}
	if pnl.Sign() >= 0 {
		if pnl.Sign() > 0 {
			if !pnl.IsUint64() {
				return domain.NewError("risk_limit", "Position profit exceeds supported range")
			}
			profit := pnl.Uint64()
			available, err := s.availableTx(ctx, tx, insurance)
			if err != nil || available < profit {
				return domain.NewError("insurance_exhausted", "Insurance fund cannot cover the requested payout")
			}
			entries = append(entries, ledger.Entry{AccountID: insurance, Direction: "debit", AmountMinor: uintString(profit)})
		}
		total := new(big.Int).Add(new(big.Int).SetUint64(margin), pnl)
		if !total.IsUint64() {
			return domain.NewError("risk_limit", "Position payout exceeds supported range")
		}
		entries = append(entries, ledger.Entry{AccountID: cash, Direction: "credit", AmountMinor: total.String()})
	} else {
		lossBig := new(big.Int).Neg(pnl)
		if !lossBig.IsUint64() {
			return domain.NewError("risk_limit", "Position loss exceeds supported range")
		}
		loss := lossBig.Uint64()
		if loss > margin {
			loss = margin
		}
		if loss > 0 {
			entries = append(entries, ledger.Entry{AccountID: insurance, Direction: "credit", AmountMinor: uintString(loss)})
		}
		if margin > loss {
			entries = append(entries, ledger.Entry{AccountID: cash, Direction: "credit", AmountMinor: uintString(margin - loss)})
		}
	}
	return s.postTx(ctx, tx, reference, "exchange:"+reference, "derivative_settlement", entries...)
}

func (s *Service) OpenLoan(ctx context.Context, userID string, input domain.LoanRequest) (domain.MarginLoan, error) {
	if err := s.featureEnabled(ctx, "lending.collateralized"); err != nil {
		return domain.MarginLoan{}, err
	}
	if _, ok := decimals[input.CollateralAsset]; !ok || input.CollateralAtomic == 0 || input.PrincipalMinor == 0 || input.AnnualRateBPS < 1 || input.AnnualRateBPS > 10_000 || len(input.IdempotencyKey) < 12 {
		return domain.MarginLoan{}, domain.NewError("validation", "Valid collateral, principal, rate 1–10000 bps, and idempotency key are required")
	}
	var existing string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM margin_loans WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); err == nil {
		return s.replayLoan(ctx, userID, existing, input)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.MarginLoan{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MarginLoan{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	mark, err := s.markPriceTx(ctx, tx, input.CollateralAsset+"-USD")
	if err != nil {
		return domain.MarginLoan{}, err
	}
	collateralUSD, err := quoteCost(input.CollateralAtomic, mark, false)
	if err != nil {
		return domain.MarginLoan{}, err
	}
	maximum := collateralUSD / 2
	if input.PrincipalMinor > maximum {
		return domain.MarginLoan{}, domain.NewError("ltv_exceeded", fmt.Sprintf("Principal exceeds 50%% LTV maximum of %d minor units", maximum))
	}
	id := uuid.NewString()
	if err = s.reserveTx(ctx, tx, userID, input.CollateralAsset, "loan-collateral:"+id, input.CollateralAtomic); err != nil {
		return domain.MarginLoan{}, err
	}
	pool, err := s.accountTx(ctx, tx, "", "lending_pool", "USD")
	if err != nil {
		return domain.MarginLoan{}, err
	}
	cash, err := s.accountTx(ctx, tx, userID, "user_cash", "USD")
	if err != nil {
		return domain.MarginLoan{}, err
	}
	available, err := s.availableTx(ctx, tx, pool)
	if err != nil || available < input.PrincipalMinor {
		return domain.MarginLoan{}, domain.NewError("liquidity_exhausted", "Lending pool has insufficient liquidity")
	}
	if err = s.postTx(ctx, tx, "loan-principal:"+id, "exchange:loan-principal:"+id, "loan_principal",
		ledger.Entry{AccountID: pool, Direction: "debit", AmountMinor: uintString(input.PrincipalMinor)},
		ledger.Entry{AccountID: cash, Direction: "credit", AmountMinor: uintString(input.PrincipalMinor)}); err != nil {
		return domain.MarginLoan{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO margin_loans(id,user_id,collateral_asset,collateral_atomic,principal_minor,annual_rate_bps,liquidation_ltv_bps,idempotency_key)
		VALUES($1,$2,$3,$4,$5,$6,8000,$7)`, id, userID, input.CollateralAsset, uintString(input.CollateralAtomic), uintString(input.PrincipalMinor), input.AnnualRateBPS, input.IdempotencyKey); err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM margin_loans WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); lookupErr != nil {
				return domain.MarginLoan{}, err
			}
			return s.replayLoan(ctx, userID, existing, input)
		}
		return domain.MarginLoan{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.MarginLoan{}, err
	}
	return s.loanByID(ctx, userID, id)
}

func (s *Service) replayLoan(ctx context.Context, userID, id string, input domain.LoanRequest) (domain.MarginLoan, error) {
	item, err := s.loanByID(ctx, userID, id)
	if err != nil {
		return domain.MarginLoan{}, err
	}
	if item.CollateralAsset != input.CollateralAsset || item.CollateralAtomic != uintString(input.CollateralAtomic) ||
		item.PrincipalMinor != uintString(input.PrincipalMinor) || item.AnnualRateBPS != input.AnnualRateBPS {
		return domain.MarginLoan{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different loan instructions")
	}
	return item, nil
}

func accrueAmount(principal uint64, rateBPS int, seconds uint64) uint64 {
	if seconds == 0 || rateBPS == 0 {
		return 0
	}
	value := mulDiv(new(big.Int).SetUint64(principal), new(big.Int).SetUint64(uint64(rateBPS)*seconds), new(big.Int).SetUint64(10_000*secondsPerYear), false)
	if !value.IsUint64() {
		return 0
	}
	return value.Uint64()
}

func (s *Service) accrueLoanTx(ctx context.Context, tx pgx.Tx, id string) error {
	var principalText string
	var rate int
	var last time.Time
	if err := tx.QueryRow(ctx, `SELECT principal_minor::text,annual_rate_bps,last_accrued_at FROM margin_loans WHERE id=$1 AND status='open' FOR UPDATE`, id).Scan(&principalText, &rate, &last); err != nil {
		return err
	}
	principal, _ := strconvParseUint(principalText)
	seconds := uint64(time.Since(last).Seconds())
	if seconds == 0 {
		return nil
	}
	interest := accrueAmount(principal, rate, seconds)
	_, err := tx.Exec(ctx, `UPDATE margin_loans SET interest_minor=interest_minor+$2,last_accrued_at=now() WHERE id=$1`, id, uintString(interest))
	return err
}

func (s *Service) loanByID(ctx context.Context, userID, id string) (domain.MarginLoan, error) {
	var item domain.MarginLoan
	var opened time.Time
	var collateralText, debtText string
	err := s.pool.QueryRow(ctx, `SELECT l.id,l.collateral_asset,l.collateral_atomic::text,l.principal_minor::text,l.interest_minor::text,
		l.annual_rate_bps,l.liquidation_ltv_bps,l.status,l.opened_at,(l.principal_minor+l.interest_minor)::text
		FROM margin_loans l WHERE l.id=$1 AND l.user_id=$2`, id, userID).Scan(&item.ID, &item.CollateralAsset, &collateralText,
		&item.PrincipalMinor, &item.InterestMinor, &item.AnnualRateBPS, &item.LiquidationLTVBPS, &item.Status, &opened, &debtText)
	if err != nil {
		return item, domain.NewError("not_found", "Loan not found")
	}
	item.CollateralAtomic = collateralText
	var markText string
	if err := s.pool.QueryRow(ctx, `SELECT price_ticks::text FROM market_ticks WHERE market=$1`, item.CollateralAsset+"-USD").Scan(&markText); err == nil {
		mark, _ := strconvParseUint(markText)
		collateral, _ := strconvParseUint(collateralText)
		debt, _ := strconvParseUint(debtText)
		value, _ := quoteCost(collateral, mark, false)
		if value > 0 {
			item.CurrentLTVBPS = int(new(big.Int).Quo(new(big.Int).Mul(new(big.Int).SetUint64(debt), big.NewInt(10_000)), new(big.Int).SetUint64(value)).Int64())
		}
	}
	item.OpenedAt = opened.UTC().Format(time.RFC3339)
	return item, nil
}

func (s *Service) Loans(ctx context.Context, userID string) ([]domain.MarginLoan, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM margin_loans WHERE user_id=$1 ORDER BY opened_at DESC`, userID)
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
	items := []domain.MarginLoan{}
	for _, id := range ids {
		item, err := s.loanByID(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) RepayLoan(ctx context.Context, userID, id string) (domain.MarginLoan, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.MarginLoan{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = s.accrueLoanTx(ctx, tx, id); err != nil {
		return domain.MarginLoan{}, err
	}
	var asset, principalText, interestText, collateralText string
	if err = tx.QueryRow(ctx, `SELECT collateral_asset,principal_minor::text,interest_minor::text,collateral_atomic::text FROM margin_loans WHERE id=$1 AND user_id=$2 AND status='open'`, id, userID).
		Scan(&asset, &principalText, &interestText, &collateralText); err != nil {
		return domain.MarginLoan{}, domain.NewError("conflict", "Open loan not found")
	}
	principal, _ := strconvParseUint(principalText)
	interest, _ := strconvParseUint(interestText)
	collateral, _ := strconvParseUint(collateralText)
	cash, _ := s.accountTx(ctx, tx, userID, "user_cash", "USD")
	pool, _ := s.accountTx(ctx, tx, "", "lending_pool", "USD")
	revenue, _ := s.accountTx(ctx, tx, "", "revenue_fees", "USD")
	available, err := s.availableTx(ctx, tx, cash)
	if err != nil {
		return domain.MarginLoan{}, err
	}
	total, _ := safeAdd(principal, interest)
	if available < total {
		return domain.MarginLoan{}, domain.NewError("insufficient_funds", "Cash balance is insufficient to repay principal and accrued interest")
	}
	entries := []ledger.Entry{{AccountID: cash, Direction: "debit", AmountMinor: uintString(total)}, {AccountID: pool, Direction: "credit", AmountMinor: principalText}}
	if interest > 0 {
		entries = append(entries, ledger.Entry{AccountID: revenue, Direction: "credit", AmountMinor: interestText})
	}
	if err = s.postTx(ctx, tx, "loan-repayment:"+id, "exchange:loan-repayment:"+id, "loan_repayment", entries...); err != nil {
		return domain.MarginLoan{}, err
	}
	if err = s.releaseTx(ctx, tx, userID, asset, "loan-repay-collateral:"+id, collateral); err != nil {
		return domain.MarginLoan{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE margin_loans SET status='repaid',closed_at=now() WHERE id=$1`, id); err != nil {
		return domain.MarginLoan{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.MarginLoan{}, err
	}
	return s.loanByID(ctx, userID, id)
}

func (s *Service) Stake(ctx context.Context, userID string, input domain.YieldRequest) (domain.YieldPosition, error) {
	if err := s.featureEnabled(ctx, "yield.staking"); err != nil {
		return domain.YieldPosition{}, err
	}
	if _, ok := decimals[input.Asset]; !ok || input.AmountAtomic == 0 || input.AnnualRateBPS > 10_000 || len(input.Protocol) < 2 || len(input.IdempotencyKey) < 12 {
		return domain.YieldPosition{}, domain.NewError("validation", "Valid asset, protocol, amount, variable rate, and idempotency key are required")
	}
	var existing string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM yield_positions WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); err == nil {
		return s.replayYield(ctx, userID, existing, input)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.YieldPosition{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.YieldPosition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id := uuid.NewString()
	if err = s.reserveTx(ctx, tx, userID, input.Asset, "stake:"+id, input.AmountAtomic); err != nil {
		return domain.YieldPosition{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO yield_positions(id,user_id,asset,protocol,amount_atomic,annual_rate_bps,idempotency_key) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, userID, input.Asset, input.Protocol, uintString(input.AmountAtomic), input.AnnualRateBPS, input.IdempotencyKey); err != nil {
		if isUniqueViolation(err) {
			_ = tx.Rollback(ctx)
			if lookupErr := s.pool.QueryRow(ctx, `SELECT id FROM yield_positions WHERE user_id=$1 AND idempotency_key=$2`, userID, input.IdempotencyKey).Scan(&existing); lookupErr != nil {
				return domain.YieldPosition{}, err
			}
			return s.replayYield(ctx, userID, existing, input)
		}
		return domain.YieldPosition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.YieldPosition{}, err
	}
	return s.yieldByID(ctx, userID, id)
}

func (s *Service) replayYield(ctx context.Context, userID, id string, input domain.YieldRequest) (domain.YieldPosition, error) {
	item, err := s.yieldByID(ctx, userID, id)
	if err != nil {
		return domain.YieldPosition{}, err
	}
	if item.Asset != input.Asset || item.Protocol != input.Protocol || item.AmountAtomic != uintString(input.AmountAtomic) || item.AnnualRateBPS != input.AnnualRateBPS {
		return domain.YieldPosition{}, domain.NewError("idempotency_conflict", "Idempotency key was already used with different yield instructions")
	}
	return item, nil
}

func (s *Service) accrueYieldTx(ctx context.Context, tx pgx.Tx, id string) error {
	var amountText string
	var rate int
	var last time.Time
	if err := tx.QueryRow(ctx, `SELECT amount_atomic::text,annual_rate_bps,last_accrued_at FROM yield_positions WHERE id=$1 AND status='active' FOR UPDATE`, id).Scan(&amountText, &rate, &last); err != nil {
		return err
	}
	amount, _ := strconvParseUint(amountText)
	seconds := uint64(time.Since(last).Seconds())
	reward := accrueAmount(amount, rate, seconds)
	_, err := tx.Exec(ctx, `UPDATE yield_positions SET reward_atomic=reward_atomic+$2,last_accrued_at=now() WHERE id=$1`, id, uintString(reward))
	return err
}

func (s *Service) yieldByID(ctx context.Context, userID, id string) (domain.YieldPosition, error) {
	var item domain.YieldPosition
	var started time.Time
	err := s.pool.QueryRow(ctx, `SELECT id,asset,protocol,amount_atomic::text,reward_atomic::text,annual_rate_bps,status,started_at FROM yield_positions WHERE id=$1 AND user_id=$2`, id, userID).
		Scan(&item.ID, &item.Asset, &item.Protocol, &item.AmountAtomic, &item.RewardAtomic, &item.AnnualRateBPS, &item.Status, &started)
	if err != nil {
		return item, domain.NewError("not_found", "Yield position not found")
	}
	item.StartedAt = started.UTC().Format(time.RFC3339)
	return item, nil
}

func (s *Service) YieldPositions(ctx context.Context, userID string) ([]domain.YieldPosition, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM yield_positions WHERE user_id=$1 ORDER BY started_at DESC`, userID)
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
	items := []domain.YieldPosition{}
	for _, id := range ids {
		item, err := s.yieldByID(ctx, userID, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) Unstake(ctx context.Context, userID, id string) (domain.YieldPosition, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.YieldPosition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = s.accrueYieldTx(ctx, tx, id); err != nil {
		return domain.YieldPosition{}, err
	}
	var asset, amountText, rewardText string
	if err = tx.QueryRow(ctx, `SELECT asset,amount_atomic::text,reward_atomic::text FROM yield_positions WHERE id=$1 AND user_id=$2 AND status='active'`, id, userID).Scan(&asset, &amountText, &rewardText); err != nil {
		return domain.YieldPosition{}, domain.NewError("conflict", "Active yield position not found")
	}
	amount, _ := strconvParseUint(amountText)
	reward, _ := strconvParseUint(rewardText)
	if err = s.releaseTx(ctx, tx, userID, asset, "unstake-principal:"+id, amount); err != nil {
		return domain.YieldPosition{}, err
	}
	if reward > 0 {
		pool, _ := s.accountTx(ctx, tx, "", "yield_rewards_pool", asset)
		user, _ := s.accountTx(ctx, tx, userID, "user_crypto", asset)
		available, err := s.availableTx(ctx, tx, pool)
		if err != nil || available < reward {
			return domain.YieldPosition{}, domain.NewError("reward_liquidity", "Reward inventory is insufficient")
		}
		if err = s.postTx(ctx, tx, "unstake-reward:"+id, "exchange:unstake-reward:"+id, "yield_reward",
			ledger.Entry{AccountID: pool, Direction: "credit", AmountMinor: rewardText},
			ledger.Entry{AccountID: user, Direction: "debit", AmountMinor: rewardText}); err != nil {
			return domain.YieldPosition{}, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE yield_positions SET status='unstaked',reward_atomic=0,closed_at=now() WHERE id=$1`, id); err != nil {
		return domain.YieldPosition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.YieldPosition{}, err
	}
	return s.yieldByID(ctx, userID, id)
}

func (s *Service) liquidateLoanIfDue(ctx context.Context, id string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = s.accrueLoanTx(ctx, tx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	var userID, asset, principalText, interestText, collateralText string
	var threshold int
	if err = tx.QueryRow(ctx, `SELECT user_id,collateral_asset,principal_minor::text,interest_minor::text,collateral_atomic::text,liquidation_ltv_bps
		FROM margin_loans WHERE id=$1 AND status='open' FOR UPDATE`, id).Scan(&userID, &asset, &principalText, &interestText, &collateralText, &threshold); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	mark, err := s.markPriceTx(ctx, tx, asset+"-USD")
	if err != nil {
		return false, err
	}
	principal, _ := strconvParseUint(principalText)
	interest, _ := strconvParseUint(interestText)
	collateral, _ := strconvParseUint(collateralText)
	debt, err := safeAdd(principal, interest)
	if err != nil {
		return false, err
	}
	value, err := quoteValue(collateral, mark)
	if err != nil {
		return false, err
	}
	debtRatio := new(big.Int).Mul(new(big.Int).SetUint64(debt), big.NewInt(10_000))
	collateralRatio := new(big.Int).Mul(value, big.NewInt(int64(threshold)))
	if debtRatio.Cmp(collateralRatio) < 0 {
		return false, tx.Commit(ctx)
	}
	proceeds := value.Uint64()
	marketMakerCash, err := s.accountTx(ctx, tx, marketMakerID, "user_cash", "USD")
	if err != nil {
		return false, err
	}
	if proceeds > 0 {
		available, err := s.availableTx(ctx, tx, marketMakerCash)
		if err != nil {
			return false, err
		}
		if available < proceeds {
			return false, domain.NewError("liquidity_exhausted", "Liquidation counterparty has insufficient cash liquidity")
		}
	}
	var shortfall uint64
	if debt > proceeds {
		shortfall = debt - proceeds
	}
	insurance, err := s.accountTx(ctx, tx, "", "insurance_fund", "USD")
	if err != nil {
		return false, err
	}
	if shortfall > 0 {
		available, err := s.availableTx(ctx, tx, insurance)
		if err != nil {
			return false, err
		}
		if available < shortfall {
			return false, domain.NewError("insurance_exhausted", "Insurance fund cannot cover the loan liquidation shortfall")
		}
	}
	pool, err := s.accountTx(ctx, tx, "", "lending_pool", "USD")
	if err != nil {
		return false, err
	}
	revenue, err := s.accountTx(ctx, tx, "", "revenue_fees", "USD")
	if err != nil {
		return false, err
	}
	cashEntries := []ledger.Entry{}
	if proceeds > 0 {
		cashEntries = append(cashEntries, ledger.Entry{AccountID: marketMakerCash, Direction: "debit", AmountMinor: uintString(proceeds)})
	}
	if shortfall > 0 {
		cashEntries = append(cashEntries, ledger.Entry{AccountID: insurance, Direction: "debit", AmountMinor: uintString(shortfall)})
	}
	cashEntries = append(cashEntries, ledger.Entry{AccountID: pool, Direction: "credit", AmountMinor: principalText})
	if interest > 0 {
		cashEntries = append(cashEntries, ledger.Entry{AccountID: revenue, Direction: "credit", AmountMinor: interestText})
	}
	if proceeds > debt {
		borrowerCash, err := s.accountTx(ctx, tx, userID, "user_cash", "USD")
		if err != nil {
			return false, err
		}
		cashEntries = append(cashEntries, ledger.Entry{AccountID: borrowerCash, Direction: "credit", AmountMinor: uintString(proceeds - debt)})
	}
	if err = s.postTx(ctx, tx, "loan-liquidation-cash:"+id, "exchange:loan-liquidation-cash:"+id, "loan_liquidation_cash", cashEntries...); err != nil {
		return false, err
	}
	suspense, err := s.accountTx(ctx, tx, "", "exchange_suspense", asset)
	if err != nil {
		return false, err
	}
	marketMakerAsset, err := s.accountTx(ctx, tx, marketMakerID, "user_crypto", asset)
	if err != nil {
		return false, err
	}
	if err = s.postTx(ctx, tx, "loan-liquidation-collateral:"+id, "exchange:loan-liquidation-collateral:"+id, "loan_liquidation_collateral",
		ledger.Entry{AccountID: suspense, Direction: "credit", AmountMinor: collateralText},
		ledger.Entry{AccountID: marketMakerAsset, Direction: "debit", AmountMinor: collateralText}); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE margin_loans SET status='liquidated',closed_at=now() WHERE id=$1 AND status='open'`, id); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) MarkRisk(ctx context.Context) error {
	if err := s.settleDatedFutures(ctx); err != nil {
		return err
	}
	if _, err := s.SettleOptions(ctx); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT id,user_id FROM derivative_positions WHERE status='open' AND ((side='long' AND liquidation_price_ticks >= (SELECT price_ticks FROM market_ticks WHERE market=derivative_positions.market)) OR (side='short' AND liquidation_price_ticks <= (SELECT price_ticks FROM market_ticks WHERE market=derivative_positions.market)))`)
	if err != nil {
		return err
	}
	type position struct{ id, userID string }
	positions := []position{}
	for rows.Next() {
		var item position
		if err := rows.Scan(&item.id, &item.userID); err != nil {
			rows.Close()
			return err
		}
		positions = append(positions, item)
	}
	rows.Close()
	for _, item := range positions {
		if _, err := s.CloseDerivative(ctx, item.userID, item.id, true); err != nil {
			return err
		}
	}
	loanRows, err := s.pool.Query(ctx, `SELECT l.id FROM margin_loans l JOIN market_ticks m ON m.market=l.collateral_asset||'-USD'
		WHERE l.status='open' AND (l.principal_minor+l.interest_minor)*10000*10000000000000000 >= l.collateral_atomic*m.price_ticks*l.liquidation_ltv_bps LIMIT 100`)
	if err != nil {
		return err
	}
	loanIDs := []string{}
	for loanRows.Next() {
		var id string
		if err := loanRows.Scan(&id); err != nil {
			loanRows.Close()
			return err
		}
		loanIDs = append(loanIDs, id)
	}
	loanRows.Close()
	for _, id := range loanIDs {
		if _, err := s.liquidateLoanIfDue(ctx, id); err != nil {
			return err
		}
	}
	return s.markPortfolioRisk(ctx)
}

func ParseUintForTest(value string) (uint64, error) { return strconv.ParseUint(value, 10, 64) }

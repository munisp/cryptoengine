package exchange

import (
	"context"
	"errors"
	"math/big"

	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

type marginRequirement struct {
	longInitial, shortInitial, longMaintenance, shortMaintenance *big.Int
}

func newMarginRequirement() *marginRequirement {
	return &marginRequirement{new(big.Int), new(big.Int), new(big.Int), new(big.Int)}
}

func (s *Service) ConfigurePortfolioMargin(ctx context.Context, userID string, enabled bool) (domain.PortfolioMarginSnapshot, error) {
	if err := s.featureEnabled(ctx, "exchange.portfolio_margin"); err != nil {
		return domain.PortfolioMarginSnapshot{}, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO portfolio_margin_accounts(user_id,enabled) VALUES($1,$2)
		ON CONFLICT(user_id) DO UPDATE SET enabled=EXCLUDED.enabled,updated_at=now()`, userID, enabled); err != nil {
		return domain.PortfolioMarginSnapshot{}, err
	}
	return s.PortfolioMargin(ctx, userID)
}

func (s *Service) PortfolioMargin(ctx context.Context, userID string) (domain.PortfolioMarginSnapshot, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.PortfolioMarginSnapshot{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item, err := s.portfolioMarginTx(ctx, tx, userID)
	if err != nil {
		return item, err
	}
	return item, tx.Commit(ctx)
}

func signedString(value *big.Int) string { return value.String() }

func (s *Service) portfolioMarginTx(ctx context.Context, tx pgx.Tx, userID string) (domain.PortfolioMarginSnapshot, error) {
	item := domain.PortfolioMarginSnapshot{}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "portfolio:"+userID); err != nil {
		return item, err
	}
	var spotHaircut, loanHaircut int
	err := tx.QueryRow(ctx, `SELECT enabled,collateral_haircut_bps,loan_collateral_haircut_bps FROM portfolio_margin_accounts WHERE user_id=$1`, userID).
		Scan(&item.Enabled, &spotHaircut, &loanHaircut)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, nil
	}
	if err != nil {
		return item, err
	}
	item.CollateralHaircutBPS, item.LoanCollateralHaircutBPS = spotHaircut, loanHaircut
	equity, initialRequirement, maintenanceRequirement := new(big.Int), new(big.Int), new(big.Int)
	cashAccount, err := s.accountTx(ctx, tx, userID, "user_cash", "USD")
	if err != nil {
		return item, err
	}
	cash, err := availableTxValue(ctx, tx, cashAccount)
	if err != nil {
		return item, err
	}
	equity.Add(equity, cash)
	item.AvailableCashMinor = cash.String()
	spotCollateral := new(big.Int)
	accounts, err := tx.Query(ctx, `SELECT id,currency FROM accounts WHERE user_id=$1 AND kind='user_crypto' ORDER BY currency`, userID)
	if err != nil {
		return item, err
	}
	type account struct{ id, currency string }
	userAccounts := []account{}
	for accounts.Next() {
		var entry account
		if err := accounts.Scan(&entry.id, &entry.currency); err != nil {
			accounts.Close()
			return item, err
		}
		userAccounts = append(userAccounts, entry)
	}
	accounts.Close()
	for _, entry := range userAccounts {
		balance, err := availableTxValue(ctx, tx, entry.id)
		if err != nil || balance.Sign() == 0 {
			continue
		}
		mark, err := s.markPriceTx(ctx, tx, entry.currency+"-USD")
		if err != nil {
			return item, err
		}
		value := mulDiv(balance, newBigUint(mark), newBigUint(costScale), false)
		value = mulDiv(value, big.NewInt(int64(spotHaircut)), big.NewInt(10_000), false)
		spotCollateral.Add(spotCollateral, value)
	}
	equity.Add(equity, spotCollateral)
	item.SpotCollateralMinor = spotCollateral.String()
	positionMargin, unrealized := new(big.Int), new(big.Int)
	requirements := map[string]*marginRequirement{}
	positions, err := tx.Query(ctx, `SELECT market,side,quantity_atomic::text,entry_price_ticks::text,margin_minor::text,maintenance_minor::text
		FROM derivative_positions WHERE user_id=$1 AND status='open' ORDER BY market,id`, userID)
	if err != nil {
		return item, err
	}
	type position struct {
		market, side, quantity, entry, margin, maintenance string
	}
	openPositions := []position{}
	for positions.Next() {
		var p position
		if err := positions.Scan(&p.market, &p.side, &p.quantity, &p.entry, &p.margin, &p.maintenance); err != nil {
			positions.Close()
			return item, err
		}
		openPositions = append(openPositions, p)
	}
	positions.Close()
	for _, p := range openPositions {
		quantity, _ := strconvParseUint(p.quantity)
		entry, _ := strconvParseUint(p.entry)
		mark, err := s.markPriceTx(ctx, tx, p.market)
		if err != nil {
			return item, err
		}
		pnl, err := signedPNL(quantity, entry, mark, p.side)
		if err != nil {
			return item, err
		}
		unrealized.Add(unrealized, pnl)
		margin, _ := new(big.Int).SetString(p.margin, 10)
		maintenance, _ := new(big.Int).SetString(p.maintenance, 10)
		positionMargin.Add(positionMargin, margin)
		requirement := requirements[p.market]
		if requirement == nil {
			requirement = newMarginRequirement()
			requirements[p.market] = requirement
		}
		if p.side == "long" {
			requirement.longInitial.Add(requirement.longInitial, margin)
			requirement.longMaintenance.Add(requirement.longMaintenance, maintenance)
		} else {
			requirement.shortInitial.Add(requirement.shortInitial, margin)
			requirement.shortMaintenance.Add(requirement.shortMaintenance, maintenance)
		}
	}
	equity.Add(equity, positionMargin)
	equity.Add(equity, unrealized)
	item.PositionMarginMinor, item.UnrealizedPnlMinor = positionMargin.String(), unrealized.String()
	for _, requirement := range requirements {
		initialRequirement.Add(initialRequirement, hedgedRequirement(requirement.longInitial, requirement.shortInitial, 5))
		maintenanceRequirement.Add(maintenanceRequirement, hedgedRequirement(requirement.longMaintenance, requirement.shortMaintenance, 2))
	}
	loanCollateral, loanDebt := new(big.Int), new(big.Int)
	loans, err := tx.Query(ctx, `SELECT collateral_asset,collateral_atomic::text,(principal_minor+interest_minor)::text FROM margin_loans WHERE user_id=$1 AND status='open'`, userID)
	if err != nil {
		return item, err
	}
	type loan struct{ asset, collateral, debt string }
	openLoans := []loan{}
	for loans.Next() {
		var l loan
		if err := loans.Scan(&l.asset, &l.collateral, &l.debt); err != nil {
			loans.Close()
			return item, err
		}
		openLoans = append(openLoans, l)
	}
	loans.Close()
	for _, l := range openLoans {
		collateral, _ := strconvParseUint(l.collateral)
		debt, _ := new(big.Int).SetString(l.debt, 10)
		mark, err := s.markPriceTx(ctx, tx, l.asset+"-USD")
		if err != nil {
			return item, err
		}
		value := mulDiv(newBigUint(collateral), newBigUint(mark), newBigUint(costScale), false)
		value = mulDiv(value, big.NewInt(int64(loanHaircut)), big.NewInt(10_000), false)
		loanCollateral.Add(loanCollateral, value)
		loanDebt.Add(loanDebt, debt)
	}
	equity.Add(equity, loanCollateral)
	equity.Sub(equity, loanDebt)
	item.LoanCollateralMinor, item.LoanDebtMinor = loanCollateral.String(), loanDebt.String()
	item.EquityMinor = equity.String()
	item.InitialRequirementMinor = initialRequirement.String()
	item.MaintenanceRequirementMinor = maintenanceRequirement.String()
	item.AvailableMarginMinor = new(big.Int).Sub(equity, initialRequirement).String()
	item.MaintenanceHealthy = equity.Cmp(maintenanceRequirement) >= 0
	return item, nil
}

func availableTxValue(ctx context.Context, tx pgx.Tx, accountID string) (*big.Int, error) {
	balance, err := ledger.AccountBalanceTx(ctx, tx, accountID)
	if err != nil {
		return new(big.Int), nil
	}
	return new(big.Int).SetUint64(balance), nil
}

func hedgedRequirement(long, short *big.Int, divisor int64) *big.Int {
	larger, smaller := long, short
	if smaller.Cmp(larger) > 0 {
		larger, smaller = smaller, larger
	}
	return new(big.Int).Add(new(big.Int).Set(larger), new(big.Int).Quo(new(big.Int).Set(smaller), big.NewInt(divisor)))
}

func (s *Service) requirePortfolioCapacityTx(ctx context.Context, tx pgx.Tx, userID string, additionalInitial uint64) error {
	var enabled bool
	if err := tx.QueryRow(ctx, `SELECT enabled FROM portfolio_margin_accounts WHERE user_id=$1`, userID).Scan(&enabled); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if !enabled {
		return nil
	}
	snapshot, err := s.portfolioMarginTx(ctx, tx, userID)
	if err != nil {
		return err
	}
	available, _ := new(big.Int).SetString(snapshot.AvailableMarginMinor, 10)
	if available.Cmp(newBigUint(additionalInitial)) < 0 {
		return domain.NewError("portfolio_margin", "Unified portfolio equity is insufficient for the additional initial-margin requirement")
	}
	return nil
}

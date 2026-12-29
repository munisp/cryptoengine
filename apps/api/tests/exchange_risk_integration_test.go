package tests

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/exchange"
)

func TestStopLimitAndPartialLiquidityExecution(t *testing.T) {
	system := newTestSystem(t)
	placeMarketBuy(t, system, "1000000")
	status, stop := system.request(t, http.MethodPost, "/v1/exchange/orders", map[string]any{
		"market": "BTC-USD", "side": "sell", "orderType": "stop_limit", "quantityAtomic": "500000",
		"limitPriceTicks": "6500000000000", "stopPriceTicks": "6600000000000", "timeInForce": "GTC",
		"clientOrderId": "stop-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, stop)
	if stop["status"] != "pending_trigger" {
		t.Fatalf("stop order activated before its trigger: %v", stop)
	}
	service := exchange.NewService(system.db.Pool, "sandbox")
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET price_ticks=6500000000000 WHERE market='BTC-USD'`); err != nil {
		t.Fatal(err)
	}
	activated, err := service.ActivateTriggers(context.Background())
	if err != nil || activated != 1 {
		t.Fatalf("stop activation failed: activated=%d err=%v", activated, err)
	}
	var stopStatus, executionPrice string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT o.status,t.price_ticks::text FROM exchange_orders o
		JOIN exchange_trades t ON t.sell_order_id=o.id WHERE o.id=$1`, stop["id"]).Scan(&stopStatus, &executionPrice); err != nil {
		t.Fatal(err)
	}
	if stopStatus != "filled" || executionPrice != "6693300000000" {
		t.Fatalf("stop-limit execution mismatch: status=%s price=%s", stopStatus, executionPrice)
	}

	status, partial := system.request(t, http.MethodPost, "/v1/exchange/orders", map[string]any{
		"market": "TRX-USD", "side": "buy", "orderType": "market", "quantityAtomic": "200000000",
		"timeInForce": "IOC", "clientOrderId": "partial-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, partial)
	if partial["status"] != "cancelled" || partial["remainingAtomic"] != "100000000" || partial["filledQuoteMinor"] != "25" {
		t.Fatalf("partial fill must settle one unit and cancel the excess: %v", partial)
	}
	var quantity string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT quantity_atomic::text FROM exchange_trades WHERE buy_order_id=$1`, partial["id"]).Scan(&quantity); err != nil {
		t.Fatal(err)
	}
	if quantity != "100000000" {
		t.Fatalf("partial trade quantity mismatch: %s", quantity)
	}
}

func TestShortAndCollateralLiquidationAccounting(t *testing.T) {
	system := newTestSystem(t)
	enableExchangeProducts(t, system)
	status, short := system.request(t, http.MethodPost, "/v1/derivatives/positions", map[string]any{
		"market": "BTC-USD", "side": "short", "quantityAtomic": "100000", "leverage": 10,
		"idempotencyKey": "short-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, short)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET price_ticks=7400000000000 WHERE market='BTC-USD'`); err != nil {
		t.Fatal(err)
	}
	service := exchange.NewService(system.db.Pool, "sandbox")
	if err := service.MarkRisk(context.Background()); err != nil {
		t.Fatal(err)
	}
	var shortStatus, realized string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT status,realized_pnl_minor::text FROM derivative_positions WHERE id=$1`, short["id"]).Scan(&shortStatus, &realized); err != nil {
		t.Fatal(err)
	}
	if shortStatus != "liquidated" || realized != "-700" {
		t.Fatalf("short liquidation PnL mismatch: status=%s pnl=%s", shortStatus, realized)
	}
	var insuranceLoss string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT e.amount_minor::text FROM ledger_entries e
		JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
		WHERE t.reference=$1 AND a.kind='insurance_fund' AND e.direction='credit'`, "derivative-close:"+short["id"].(string)).Scan(&insuranceLoss); err != nil {
		t.Fatal(err)
	}
	if insuranceLoss != "670" {
		t.Fatalf("short loss must be capped at margin and settled to insurance: %s", insuranceLoss)
	}

	placeMarketBuy(t, system, "1000000")
	status, loan := system.request(t, http.MethodPost, "/v1/lending/loans", map[string]any{
		"collateralAsset": "BTC", "collateralAtomic": "1000000", "principalMinor": "10000",
		"annualRateBps": 500, "idempotencyKey": "loan-liquidation-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, loan)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET price_ticks=1250000000000 WHERE market='BTC-USD'`); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRisk(context.Background()); err != nil {
		t.Fatal(err)
	}
	var loanStatus string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT status FROM margin_loans WHERE id=$1`, loan["id"]).Scan(&loanStatus); err != nil {
		t.Fatal(err)
	}
	if loanStatus != "liquidated" {
		t.Fatalf("loan did not liquidate at 80%% LTV: %s", loanStatus)
	}
	var principal, residual, collateral string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT
		(SELECT e.amount_minor::text FROM ledger_entries e JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
			WHERE t.reference=$1 AND a.kind='lending_pool' AND e.direction='credit'),
		(SELECT e.amount_minor::text FROM ledger_entries e JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
			WHERE t.reference=$1 AND a.user_id='00000000-0000-4000-8000-000000000001' AND e.direction='credit'),
		(SELECT e.amount_minor::text FROM ledger_entries e JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
			WHERE t.kind='loan_liquidation_collateral' AND t.reference=$2 AND a.kind='exchange_suspense' AND e.direction='credit')`,
		"loan-liquidation-cash:"+loan["id"].(string), "loan-liquidation-collateral:"+loan["id"].(string)).Scan(&principal, &residual, &collateral); err != nil {
		t.Fatal(err)
	}
	if principal != "10000" || residual != "2500" || collateral != "1000000" {
		t.Fatalf("loan liquidation settlement mismatch: principal=%s residual=%s collateral=%s", principal, residual, collateral)
	}
	if err := service.MarkRisk(context.Background()); err != nil {
		t.Fatal(err)
	}
	var liquidationEntries int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM ledger_transactions WHERE reference IN ($1,$2)`,
		"loan-liquidation-cash:"+loan["id"].(string), "loan-liquidation-collateral:"+loan["id"].(string)).Scan(&liquidationEntries); err != nil {
		t.Fatal(err)
	}
	if liquidationEntries != 2 {
		t.Fatalf("loan liquidation was not idempotent: %d transactions", liquidationEntries)
	}
}

func TestLoanLiquidationShortfallUsesInsurance(t *testing.T) {
	system := newTestSystem(t)
	enableExchangeProducts(t, system)
	placeMarketBuy(t, system, "1000000")
	status, loan := system.request(t, http.MethodPost, "/v1/lending/loans", map[string]any{
		"collateralAsset": "BTC", "collateralAtomic": "1000000", "principalMinor": "10000",
		"annualRateBps": 500, "idempotencyKey": "loan-gap-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, loan)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET price_ticks=1 WHERE market='BTC-USD'`); err != nil {
		t.Fatal(err)
	}
	service := exchange.NewService(system.db.Pool, "sandbox")
	if err := service.MarkRisk(context.Background()); err != nil {
		t.Fatal(err)
	}
	var statusText, insuranceDebit, poolCredit string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT l.status,
		(SELECT e.amount_minor::text FROM ledger_entries e JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
			WHERE t.reference=$2 AND a.kind='insurance_fund' AND e.direction='debit'),
		(SELECT e.amount_minor::text FROM ledger_entries e JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
			WHERE t.reference=$2 AND a.kind='lending_pool' AND e.direction='credit')
		FROM margin_loans l WHERE l.id=$1`, loan["id"], "loan-liquidation-cash:"+loan["id"].(string)).Scan(&statusText, &insuranceDebit, &poolCredit); err != nil {
		t.Fatal(err)
	}
	if statusText != "liquidated" || insuranceDebit != "10000" || poolCredit != "10000" {
		t.Fatalf("gap liquidation was not covered exactly: status=%s insurance=%s pool=%s", statusText, insuranceDebit, poolCredit)
	}
}

func TestConcurrentClientOrderReplayAndReservation(t *testing.T) {
	system := newTestSystem(t)
	service := exchange.NewService(system.db.Pool, "sandbox")
	opening := cashBalance(t, system)
	input := domain.OrderRequest{
		Market: "BTC-USD", Side: "buy", OrderType: "market", QuantityAtomic: 1_000_000,
		TimeInForce: "IOC", ClientOrderID: "concurrent-" + uuid.NewString(),
	}
	const workers = 8
	start := make(chan struct{})
	results := make(chan struct {
		order domain.ExchangeOrder
		err   error
	}, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			order, err := service.PlaceOrder(context.Background(), "00000000-0000-4000-8000-000000000001", input)
			results <- struct {
				order domain.ExchangeOrder
				err   error
			}{order: order, err: err}
		}()
	}
	close(start)
	group.Wait()
	close(results)
	var orderID string
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent replay failed: %v", result.err)
		}
		if orderID == "" {
			orderID = result.order.ID
		}
		if result.order.ID != orderID || result.order.Status != "filled" {
			t.Fatalf("concurrent replay returned another execution: %v", result.order)
		}
	}
	var orders, trades int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM exchange_orders WHERE client_order_id=$1),
		(SELECT count(*) FROM exchange_trades WHERE buy_order_id=$2)`, input.ClientOrderID, orderID).Scan(&orders, &trades); err != nil {
		t.Fatal(err)
	}
	if orders != 1 || trades != 1 {
		t.Fatalf("concurrent replay duplicated execution: orders=%d trades=%d", orders, trades)
	}
	if got := cashBalance(t, system); got != opening-67_403 {
		t.Fatalf("concurrent replay posted cash more than once: got=%d want=%d", got, opening-67_403)
	}
	conflicting := input
	conflicting.QuantityAtomic = 2_000_000
	if _, err := service.PlaceOrder(context.Background(), "00000000-0000-4000-8000-000000000001", conflicting); err == nil {
		t.Fatal("client order ID reuse with different instructions was accepted")
	}
}

func TestInstitutionalReplayConflictsAndExactReservations(t *testing.T) {
	system := newTestSystem(t)
	enableExchangeProducts(t, system)
	placeMarketBuy(t, system, "1000000")
	service := exchange.NewService(system.db.Pool, "sandbox")
	ctx := context.Background()
	const userID = "00000000-0000-4000-8000-000000000001"

	derivativeInput := domain.DerivativeRequest{
		Market: "BTC-USD", Side: "long", QuantityAtomic: 100000, Leverage: 2,
		IdempotencyKey: "derivative-replay-" + uuid.NewString(),
	}
	openingCash := cashBalance(t, system)
	const workers = 8
	start := make(chan struct{})
	results := make(chan struct {
		position domain.DerivativePosition
		err      error
	}, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			position, err := service.OpenDerivative(ctx, userID, derivativeInput)
			results <- struct {
				position domain.DerivativePosition
				err      error
			}{position, err}
		}()
	}
	close(start)
	group.Wait()
	close(results)
	var derivativeID string
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent derivative replay failed: %v", result.err)
		}
		if derivativeID == "" {
			derivativeID = result.position.ID
		}
		if result.position.ID != derivativeID || result.position.MarginMinor != "3354" {
			t.Fatalf("derivative replay or rounded-up margin mismatch: %+v", result.position)
		}
	}
	if got := cashBalance(t, system); got != openingCash-3354 {
		t.Fatalf("concurrent derivative reservations posted more than once: got=%d want=%d", got, openingCash-3354)
	}
	var derivativeCount, derivativeReservations int
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM derivative_positions WHERE idempotency_key=$1),
		(SELECT count(*) FROM ledger_transactions WHERE reference=$2)`, derivativeInput.IdempotencyKey, "derivative:"+derivativeID+":reserve").
		Scan(&derivativeCount, &derivativeReservations); err != nil {
		t.Fatal(err)
	}
	if derivativeCount != 1 || derivativeReservations != 1 {
		t.Fatalf("derivative replay duplicated state: positions=%d reservations=%d", derivativeCount, derivativeReservations)
	}
	conflictingDerivative := derivativeInput
	conflictingDerivative.QuantityAtomic++
	if _, err := service.OpenDerivative(ctx, userID, conflictingDerivative); err == nil {
		t.Fatal("derivative idempotency key reuse with different quantity was accepted")
	}

	loanInput := domain.LoanRequest{
		CollateralAsset: "BTC", CollateralAtomic: 500000, PrincipalMinor: 10000, AnnualRateBPS: 500,
		IdempotencyKey: "loan-replay-" + uuid.NewString(),
	}
	loan, err := service.OpenLoan(ctx, userID, loanInput)
	if err != nil {
		t.Fatal(err)
	}
	loanReplay, err := service.OpenLoan(ctx, userID, loanInput)
	if err != nil || loanReplay.ID != loan.ID {
		t.Fatalf("loan replay did not return the original position: replay=%+v err=%v", loanReplay, err)
	}
	conflictingLoan := loanInput
	conflictingLoan.PrincipalMinor++
	if _, err := service.OpenLoan(ctx, userID, conflictingLoan); err == nil {
		t.Fatal("loan idempotency key reuse with different principal was accepted")
	}
	var loanCount, collateralReservations, principalPostings int
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM margin_loans WHERE idempotency_key=$1),
		(SELECT count(*) FROM ledger_transactions WHERE reference=$2),
		(SELECT count(*) FROM ledger_transactions WHERE reference=$3)`,
		loanInput.IdempotencyKey, "loan-collateral:"+loan.ID+":reserve", "loan-principal:"+loan.ID).
		Scan(&loanCount, &collateralReservations, &principalPostings); err != nil {
		t.Fatal(err)
	}
	if loanCount != 1 || collateralReservations != 1 || principalPostings != 1 {
		t.Fatalf("loan replay duplicated accounting: loans=%d collateral=%d principal=%d", loanCount, collateralReservations, principalPostings)
	}

	yieldInput := domain.YieldRequest{
		Asset: "BTC", Protocol: "sandbox-validator", AmountAtomic: 100000, AnnualRateBPS: 1000,
		IdempotencyKey: "yield-replay-" + uuid.NewString(),
	}
	stake, err := service.Stake(ctx, userID, yieldInput)
	if err != nil {
		t.Fatal(err)
	}
	stakeReplay, err := service.Stake(ctx, userID, yieldInput)
	if err != nil || stakeReplay.ID != stake.ID {
		t.Fatalf("yield replay did not return the original position: replay=%+v err=%v", stakeReplay, err)
	}
	conflictingYield := yieldInput
	conflictingYield.AmountAtomic++
	if _, err := service.Stake(ctx, userID, conflictingYield); err == nil {
		t.Fatal("yield idempotency key reuse with different amount was accepted")
	}
	var yieldCount, stakeReservations int
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM yield_positions WHERE idempotency_key=$1),
		(SELECT count(*) FROM ledger_transactions WHERE reference=$2)`, yieldInput.IdempotencyKey, "stake:"+stake.ID+":reserve").
		Scan(&yieldCount, &stakeReservations); err != nil {
		t.Fatal(err)
	}
	if yieldCount != 1 || stakeReservations != 1 {
		t.Fatalf("yield replay duplicated accounting: positions=%d reservations=%d", yieldCount, stakeReservations)
	}

	var availableAsset string
	if err := system.db.Pool.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status='posted')
		WHERE a.user_id=$1 AND a.kind='user_crypto' AND a.currency='BTC' GROUP BY a.id`, userID).Scan(&availableAsset); err != nil {
		t.Fatal(err)
	}
	if availableAsset != "400000" {
		t.Fatalf("loan and stake reservations did not preserve exact available collateral: %s", availableAsset)
	}
}

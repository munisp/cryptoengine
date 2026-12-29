package tests

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func enableExchangeProducts(t *testing.T, system *testSystem) {
	t.Helper()
	_, err := system.db.Pool.Exec(context.Background(), `UPDATE feature_flags SET enabled=true WHERE key IN ('exchange.derivatives','lending.collateralized','yield.staking')`)
	if err != nil {
		t.Fatal(err)
	}
}

func placeMarketBuy(t *testing.T, system *testSystem, quantity string) map[string]any {
	t.Helper()
	status, order := system.request(t, http.MethodPost, "/v1/exchange/orders", map[string]any{
		"market": "BTC-USD", "side": "buy", "orderType": "market", "quantityAtomic": quantity,
		"timeInForce": "IOC", "clientOrderId": "test-market-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, order)
	return order
}

func TestExchangeMatchingIdempotencyAndCancellation(t *testing.T) {
	system := newTestSystem(t)
	opening := cashBalance(t, system)
	input := map[string]any{
		"market": "BTC-USD", "side": "buy", "orderType": "market", "quantityAtomic": "1000000",
		"timeInForce": "IOC", "clientOrderId": "test-fill-" + uuid.NewString(),
	}
	status, order := system.request(t, http.MethodPost, "/v1/exchange/orders", input, system.token, nil)
	requireStatus(t, http.StatusCreated, status, order)
	if order["status"] != "filled" || order["filledQuoteMinor"] != "67067" {
		t.Fatalf("unexpected market execution: %v", order)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/exchange/orders", input, system.token, nil)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != order["id"] {
		t.Fatal("client order replay created another order")
	}
	if got := cashBalance(t, system); got != opening-67403 {
		t.Fatalf("cash settlement mismatch: got=%d want=%d", got, opening-67403)
	}
	status, trades := system.request(t, http.MethodGet, "/v1/exchange/trades?market=BTC-USD", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, trades)
	if len(responseItems(t, trades)) != 1 {
		t.Fatalf("expected one customer trade: %v", trades)
	}
	var assetBalance string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status='posted')
		WHERE a.user_id='00000000-0000-4000-8000-000000000001' AND a.kind='user_crypto' AND a.currency='BTC' GROUP BY a.id`).Scan(&assetBalance); err != nil {
		t.Fatal(err)
	}
	if assetBalance != "1000000" {
		t.Fatalf("asset settlement mismatch: %s", assetBalance)
	}

	limitInput := map[string]any{
		"market": "BTC-USD", "side": "buy", "orderType": "limit", "quantityAtomic": "1000000",
		"limitPriceTicks": "6000000000000", "timeInForce": "GTC", "clientOrderId": "test-resting-" + uuid.NewString(),
	}
	status, resting := system.request(t, http.MethodPost, "/v1/exchange/orders", limitInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, resting)
	if resting["status"] != "open" {
		t.Fatalf("limit order unexpectedly executed: %v", resting)
	}
	status, cancelled := system.request(t, http.MethodPost, "/v1/exchange/orders/"+resting["id"].(string)+"/cancel", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, cancelled)
	if cancelled["status"] != "cancelled" {
		t.Fatalf("cancellation failed: %v", cancelled)
	}
	status, book := system.request(t, http.MethodGet, "/v1/exchange/markets/BTC-USD/book", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, book)
	if book["market"] != "BTC-USD" || len(book["asks"].([]any)) == 0 || len(book["bids"].([]any)) == 0 {
		t.Fatalf("order book is incomplete: %v", book)
	}
}

func TestDerivativesLoansAndYieldAccounting(t *testing.T) {
	system := newTestSystem(t)
	enableExchangeProducts(t, system)
	placeMarketBuy(t, system, "1000000")

	status, position := system.request(t, http.MethodPost, "/v1/derivatives/positions", map[string]any{
		"market": "BTC-USD", "side": "long", "quantityAtomic": "100000", "leverage": 2,
		"idempotencyKey": "derivative-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, position)
	if position["status"] != "open" || position["liquidationPriceTicks"] == "0" {
		t.Fatalf("derivative was not risk priced: %v", position)
	}
	status, closed := system.request(t, http.MethodPost, "/v1/derivatives/positions/"+position["id"].(string)+"/close", map[string]any{}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, closed)
	if closed["status"] != "closed" {
		t.Fatalf("derivative did not close: %v", closed)
	}

	status, loan := system.request(t, http.MethodPost, "/v1/lending/loans", map[string]any{
		"collateralAsset": "BTC", "collateralAtomic": "1000000", "principalMinor": "10000",
		"annualRateBps": 500, "idempotencyKey": "loan-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, loan)
	loanID := loan["id"].(string)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE margin_loans SET last_accrued_at=now()-interval '365 days' WHERE id=$1`, loanID); err != nil {
		t.Fatal(err)
	}
	status, repaid := system.request(t, http.MethodPost, "/v1/lending/loans/"+loanID+"/repay", map[string]any{}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, repaid)
	if repaid["status"] != "repaid" || repaid["interestMinor"] != "500" {
		// Exact integer accrual must produce one year of simple interest.
		t.Fatalf("loan interest or repayment mismatch: %v", repaid)
	}

	status, stake := system.request(t, http.MethodPost, "/v1/yield/positions", map[string]any{
		"asset": "BTC", "protocol": "sandbox-validator", "amountAtomic": "100000", "annualRateBps": 1000,
		"idempotencyKey": "stake-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, stake)
	stakeID := stake["id"].(string)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE yield_positions SET last_accrued_at=now()-interval '365 days' WHERE id=$1`, stakeID); err != nil {
		t.Fatal(err)
	}
	status, unstaked := system.request(t, http.MethodPost, "/v1/yield/positions/"+stakeID+"/unstake", map[string]any{}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, unstaked)
	if unstaked["status"] != "unstaked" {
		t.Fatalf("yield position did not close: %v", unstaked)
	}
	var reward string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT amount_minor::text FROM ledger_entries e
		JOIN ledger_transactions t ON t.id=e.transaction_id JOIN accounts a ON a.id=e.account_id
		WHERE t.kind='yield_reward' AND a.user_id='00000000-0000-4000-8000-000000000001' ORDER BY e.id DESC LIMIT 1`).Scan(&reward); err != nil {
		t.Fatal(err)
	}
	if reward != "10000" {
		t.Fatalf("exact reward accrual mismatch: %s", reward)
	}
}

func TestDerivativeLiquidationAndRecurringConfiguration(t *testing.T) {
	system := newTestSystem(t)
	enableExchangeProducts(t, system)
	status, position := system.request(t, http.MethodPost, "/v1/derivatives/positions", map[string]any{
		"market": "BTC-USD", "side": "long", "quantityAtomic": "100000", "leverage": 10,
		"idempotencyKey": "liquidation-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, position)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET price_ticks=1 WHERE market='BTC-USD'`); err != nil {
		t.Fatal(err)
	}
	status, marked := system.request(t, http.MethodPost, "/v1/ops/exchange/mark-risk", map[string]any{}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, marked)
	status, positions := system.request(t, http.MethodGet, "/v1/derivatives/positions", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, positions)
	if responseItems(t, positions)[0].(map[string]any)["status"] != "liquidated" {
		t.Fatalf("position was not liquidated at the risk threshold: %v", positions)
	}

	status, recurring := system.request(t, http.MethodPost, "/v1/exchange/recurring", map[string]any{
		"market": "BTC-USD", "amountMinor": "1000", "cadence": "weekly",
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, recurring)
	status, paused := system.request(t, http.MethodPatch, "/v1/exchange/recurring/"+recurring["id"].(string), map[string]any{"action": "pause"}, system.token, nil)
	requireStatus(t, http.StatusOK, status, paused)
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET observed_at=$1 WHERE market='BTC-USD'`, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

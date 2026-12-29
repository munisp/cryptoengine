package tests

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/exchange"
)

func TestBracketOCOSchedulingAndRecurringExecution(t *testing.T) {
	system := newTestSystem(t)
	service := exchange.NewService(system.db.Pool, "sandbox")
	status, bracket := system.request(t, http.MethodPost, "/v1/exchange/orders", map[string]any{
		"market": "BTC-USD", "side": "buy", "orderType": "bracket", "quantityAtomic": "1000000",
		"limitPriceTicks": "7000000000000", "stopPriceTicks": "6000000000000", "takeProfitTicks": "7200000000000",
		"timeInForce": "GTC", "clientOrderId": "bracket-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, bracket)
	if bracket["status"] != "filled" {
		t.Fatalf("bracket entry did not fill: %v", bracket)
	}
	var reserved string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT COALESCE(sum(reserved_minor),0)::text FROM exchange_orders WHERE parent_order_id=$1`, bracket["id"]).Scan(&reserved); err != nil {
		t.Fatal(err)
	}
	if reserved != "1000000" {
		t.Fatalf("OCO siblings must share one reservation, got %s", reserved)
	}
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE market_ticks SET price_ticks=5900000000000 WHERE market='BTC-USD'`); err != nil {
		t.Fatal(err)
	}
	if err := service.RunScheduled(context.Background()); err != nil {
		t.Fatal(err)
	}
	var filled, cancelled int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE status='filled'),count(*) FILTER (WHERE status='cancelled') FROM exchange_orders WHERE parent_order_id=$1`, bracket["id"]).Scan(&filled, &cancelled); err != nil {
		t.Fatal(err)
	}
	if filled != 1 || cancelled != 1 {
		t.Fatalf("OCO execution must fill one leg and cancel its sibling: filled=%d cancelled=%d", filled, cancelled)
	}

	status, twap := system.request(t, http.MethodPost, "/v1/exchange/orders", map[string]any{
		"market": "BTC-USD", "side": "buy", "orderType": "twap", "quantityAtomic": "4000000",
		"twapSlices": 2, "twapIntervalSeconds": 60, "timeInForce": "GTC", "clientOrderId": "twap-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, twap)
	if twap["remainingAtomic"] != "2000000" || twap["status"] != "partially_filled" {
		t.Fatalf("unexpected first TWAP slice: %v", twap)
	}
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE exchange_orders SET next_run_at=now()-interval '1 second' WHERE id=$1`, twap["id"]); err != nil {
		t.Fatal(err)
	}
	if err := service.RunScheduled(context.Background()); err != nil {
		t.Fatal(err)
	}
	status, completed := system.request(t, http.MethodGet, "/v1/exchange/orders", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, completed)
	var finalTWAP map[string]any
	for _, raw := range responseItems(t, completed) {
		item := raw.(map[string]any)
		if item["id"] == twap["id"] {
			finalTWAP = item
		}
	}
	if finalTWAP == nil || finalTWAP["status"] != "filled" || finalTWAP["remainingAtomic"] != "0" {
		t.Fatalf("TWAP did not complete from actual fills: %v", finalTWAP)
	}

	status, recurring := system.request(t, http.MethodPost, "/v1/exchange/recurring", map[string]any{
		"market": "BTC-USD", "amountMinor": "1000", "cadence": "daily",
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, recurring)
	if err := service.RunScheduled(context.Background()); err != nil {
		t.Fatal(err)
	}
	var nextRun time.Time
	var executions int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT r.next_run_at,count(o.id) FROM recurring_buys r
		LEFT JOIN exchange_orders o ON o.client_order_id LIKE 'recurring:'||r.id||':%' WHERE r.id=$1 GROUP BY r.next_run_at`, recurring["id"]).Scan(&nextRun, &executions); err != nil {
		t.Fatal(err)
	}
	if executions != 1 || !nextRun.After(time.Now()) {
		t.Fatalf("recurring buy did not execute and advance: executions=%d next=%s", executions, nextRun)
	}
}

func TestOCOPartialFillCancelsSiblingAndPreservesRemainingReservation(t *testing.T) {
	system := newTestSystem(t)
	service := exchange.NewService(system.db.Pool, "sandbox")
	ctx := context.Background()
	const marketMaker = "00000000-0000-4000-8000-000000000e01"
	bracketInput := map[string]any{
		"market": "BTC-USD", "side": "buy", "orderType": "bracket", "quantityAtomic": "1000000",
		"limitPriceTicks": "7000000000000", "stopPriceTicks": "6000000000000", "takeProfitTicks": "7200000000000",
		"timeInForce": "GTC", "clientOrderId": "bracket-partial-" + uuid.NewString(),
	}
	status, bracket := system.request(t, http.MethodPost, "/v1/exchange/orders", bracketInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, bracket)
	if bracket["status"] != "filled" {
		t.Fatalf("bracket entry did not fill: %v", bracket)
	}
	var takeProfitID, stopID string
	if err := system.db.Pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE parent_order_id=$1 AND order_type='limit'`, bracket["id"]).Scan(&takeProfitID); err != nil {
		t.Fatal(err)
	}
	if err := system.db.Pool.QueryRow(ctx, `SELECT id FROM exchange_orders WHERE parent_order_id=$1 AND order_type='stop_limit'`, bracket["id"]).Scan(&stopID); err != nil {
		t.Fatal(err)
	}

	// Remove the lower seeded ask so this counterparty order executes only
	// 0.004 BTC against the bracket's 0.01 BTC take-profit leg.
	if _, err := service.CancelOrderByClientID(ctx, marketMaker, "seed:BTC-USD:sell"); err != nil {
		t.Fatal(err)
	}
	liquidity, err := service.PlaceOrder(ctx, marketMaker, domain.OrderRequest{
		Market: "BTC-USD", Side: "buy", OrderType: "limit", QuantityAtomic: 400000,
		LimitPriceTicks: 7200000000000, TimeInForce: "GTC", ClientOrderID: "oco-partial-liquidity-" + uuid.NewString(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if liquidity.Status != "filled" || liquidity.RemainingAtomic != "0" {
		t.Fatalf("partial-fill counterparty did not execute as intended: %+v", liquidity)
	}

	var takeStatus, takeRemaining, takeReserved string
	if err := system.db.Pool.QueryRow(ctx, `SELECT status,remaining_atomic::text,reserved_minor::text FROM exchange_orders WHERE id=$1`, takeProfitID).
		Scan(&takeStatus, &takeRemaining, &takeReserved); err != nil {
		t.Fatal(err)
	}
	if takeStatus != "partially_filled" || takeRemaining != "600000" || takeReserved != "600000" {
		t.Fatalf("partially filled OCO leg lost its remaining reservation: status=%s remaining=%s reserved=%s", takeStatus, takeRemaining, takeReserved)
	}
	var stopStatus, stopRemaining, stopReserved string
	if err := system.db.Pool.QueryRow(ctx, `SELECT status,remaining_atomic::text,reserved_minor::text FROM exchange_orders WHERE id=$1`, stopID).
		Scan(&stopStatus, &stopRemaining, &stopReserved); err != nil {
		t.Fatal(err)
	}
	if stopStatus != "cancelled" || stopRemaining != "0" || stopReserved != "0" {
		t.Fatalf("any OCO execution must cancel the untouched sibling: status=%s remaining=%s reserved=%s", stopStatus, stopRemaining, stopReserved)
	}
	var cancellationEvents int
	if err := system.db.Pool.QueryRow(ctx, `SELECT count(*) FROM exchange_order_events WHERE order_id=$1 AND event_type='oco_sibling_cancelled'`, stopID).Scan(&cancellationEvents); err != nil {
		t.Fatal(err)
	}
	if cancellationEvents != 1 {
		t.Fatalf("OCO sibling cancellation must be recorded exactly once: %d", cancellationEvents)
	}

	// The executed 0.004 BTC left suspense; the remaining 0.006 BTC must stay
	// reserved until the surviving take-profit leg executes or is cancelled.
	var customerAsset, suspenseAsset string
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		 FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status='posted')
		 WHERE a.user_id='00000000-0000-4000-8000-000000000001' AND a.kind='user_crypto' AND a.currency='BTC'),
		(SELECT COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		 FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status='posted')
		 WHERE a.user_id IS NULL AND a.kind='exchange_suspense' AND a.currency='BTC')`).Scan(&customerAsset, &suspenseAsset); err != nil {
		t.Fatal(err)
	}
	if customerAsset != "0" || suspenseAsset != "600000" {
		t.Fatalf("partial OCO settlement or reservation mismatch: customer=%s suspense=%s", customerAsset, suspenseAsset)
	}

	status, replay := system.request(t, http.MethodPost, "/v1/exchange/orders", bracketInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != bracket["id"] {
		t.Fatal("bracket replay created another entry and exit group")
	}
	var children, trades int
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM exchange_orders WHERE parent_order_id=$1),
		(SELECT count(*) FROM exchange_trades)`, bracket["id"]).Scan(&children, &trades); err != nil {
		t.Fatal(err)
	}
	if children != 2 || trades != 2 {
		t.Fatalf("bracket replay duplicated exits or executions: children=%d trades=%d", children, trades)
	}

	status, cancelled := system.request(t, http.MethodPost, "/v1/exchange/orders/"+takeProfitID+"/cancel", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, cancelled)
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		 FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status='posted')
		 WHERE a.user_id='00000000-0000-4000-8000-000000000001' AND a.kind='user_crypto' AND a.currency='BTC'),
		(SELECT COALESCE(sum(CASE WHEN e.direction=a.normal_balance THEN e.amount_minor ELSE -e.amount_minor END),0)::text
		 FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id AND EXISTS(SELECT 1 FROM ledger_transactions t WHERE t.id=e.transaction_id AND t.status='posted')
		 WHERE a.user_id IS NULL AND a.kind='exchange_suspense' AND a.currency='BTC')`).Scan(&customerAsset, &suspenseAsset); err != nil {
		t.Fatal(err)
	}
	if customerAsset != "600000" || suspenseAsset != "0" {
		t.Fatalf("surviving OCO cancellation did not release exactly the remainder: customer=%s suspense=%s", customerAsset, suspenseAsset)
	}
}

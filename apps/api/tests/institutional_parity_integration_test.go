package tests

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

func enableInstitutionalParity(t *testing.T, system *testSystem) {
	t.Helper()
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE feature_flags SET enabled=true WHERE key IN
		('exchange.derivatives','exchange.execution_algorithms','exchange.rfq','exchange.portfolio_margin','exchange.options')`); err != nil {
		t.Fatal(err)
	}
}

func TestUnifiedPortfolioMarginAndDatedFutureExpiry(t *testing.T) {
	system := newTestSystem(t)
	enableInstitutionalParity(t, system)
	status, configured := system.request(t, http.MethodPut, "/v1/portfolio-margin", map[string]any{"enabled": true}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, configured)
	openingCash := cashBalance(t, system)
	for _, side := range []string{"long", "short"} {
		status, position := system.request(t, http.MethodPost, "/v1/derivatives/positions", map[string]any{
			"market": "BTC-USD", "side": side, "quantityAtomic": "100000", "leverage": 2,
			"idempotencyKey": "portfolio-" + side + "-" + uuid.NewString(),
		}, system.token, staffHeaders)
		requireStatus(t, http.StatusCreated, status, position)
	}
	_, snapshot := system.request(t, http.MethodGet, "/v1/portfolio-margin", nil, system.token, nil)
	if snapshot["enabled"] != true || snapshot["maintenanceHealthy"] != true {
		t.Fatalf("portfolio configuration or health mismatch: %v", snapshot)
	}
	if snapshot["initialRequirementMinor"] != "4020" || snapshot["maintenanceRequirementMinor"] != "100" {
		t.Fatalf("hedged portfolio requirements must offset opposing legs exactly: %v", snapshot)
	}
	if snapshot["equityMinor"] != uint64String(openingCash) || snapshot["positionMarginMinor"] != "6700" {
		t.Fatalf("portfolio equity double-counted or omitted reserved margin: %v", snapshot)
	}

	expiry := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	status, future := system.request(t, http.MethodPost, "/v1/derivatives/positions", map[string]any{
		"market": "BTC-USD", "side": "long", "quantityAtomic": "10000", "leverage": 2,
		"instrumentType": "dated_future", "expiryAt": expiry, "idempotencyKey": "dated-" + uuid.NewString(),
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, future)
	if future["instrumentType"] != "dated_future" || future["expiryAt"] != expiry {
		t.Fatalf("dated future terms were not persisted: %v", future)
	}
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE derivative_positions SET expiry_at=now()-interval '1 second' WHERE id=$1`, future["id"]); err != nil {
		t.Fatal(err)
	}
	if err := system.exchange.MarkRisk(context.Background()); err != nil {
		t.Fatal(err)
	}
	var futureStatus string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT status FROM derivative_positions WHERE id=$1`, future["id"]).Scan(&futureStatus); err != nil {
		t.Fatal(err)
	}
	if futureStatus != "expired" {
		t.Fatalf("dated future did not settle at expiry: %s", futureStatus)
	}
}

func TestCashSettledOptionPremiumAndPayoff(t *testing.T) {
	system := newTestSystem(t)
	enableInstitutionalParity(t, system)
	openingCash := cashBalance(t, system)
	input := map[string]any{
		"market": "BTC-USD", "optionType": "call", "quantityAtomic": "100000", "strikePriceTicks": "6000000000000",
		"maxPremiumMinor": "10000", "expiryAt": time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"idempotencyKey": "option-" + uuid.NewString(),
	}
	status, option := system.request(t, http.MethodPost, "/v1/options/positions", input, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, option)
	if option["premiumMinor"] != "701" || option["currentPayoffMinor"] != "700" {
		t.Fatalf("exact option premium or intrinsic value mismatch: %v", option)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/options/positions", input, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != option["id"] {
		t.Fatal("option idempotent replay opened another position")
	}
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE option_positions SET expiry_at=now()-interval '1 second' WHERE id=$1`, option["id"]); err != nil {
		t.Fatal(err)
	}
	settled, err := system.exchange.SettleOptions(context.Background())
	if err != nil || settled != 1 {
		t.Fatalf("option settlement failed: settled=%d err=%v", settled, err)
	}
	var statusText, payoff string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT status,payoff_minor::text FROM option_positions WHERE id=$1`, option["id"]).Scan(&statusText, &payoff); err != nil {
		t.Fatal(err)
	}
	if statusText != "expired" || payoff != "700" {
		t.Fatalf("option settlement terms mismatch: status=%s payoff=%s", statusText, payoff)
	}
	if got := cashBalance(t, system); got != openingCash-1 {
		t.Fatalf("long option must cost exactly premium minus payoff: got=%d want=%d", got, openingCash-1)
	}
	settled, err = system.exchange.SettleOptions(context.Background())
	if err != nil || settled != 0 {
		t.Fatalf("option settlement was not idempotent: settled=%d err=%v", settled, err)
	}
}

func TestRFQExecutionAndAlgorithmicSchedules(t *testing.T) {
	system := newTestSystem(t)
	status, snapshot := system.request(t, http.MethodGet, "/v1/exchange/direct/BTC-USD/snapshot", nil, "", nil)
	requireStatus(t, http.StatusOK, status, snapshot)
	if snapshot["type"] != "snapshot" || snapshot["marketId"] != "BTC-USD" || snapshot["sequence"] == nil {
		t.Fatalf("direct market-data snapshot is not sequence aware: %v", snapshot)
	}
	enableInstitutionalParity(t, system)
	rfqInput := map[string]any{"market": "BTC-USD", "side": "buy", "quantityAtomic": "100000", "idempotencyKey": "rfq-" + uuid.NewString()}
	status, rfq := system.request(t, http.MethodPost, "/v1/exchange/rfqs", rfqInput, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, rfq)
	if rfq["providerMode"] != "simulator" || len(rfq["candidates"].([]any)) != 3 || rfq["winningProvider"] == "" {
		t.Fatalf("RFQ candidate evidence is incomplete: %v", rfq)
	}
	status, accepted := system.request(t, http.MethodPost, "/v1/exchange/rfqs/"+rfq["id"].(string)+"/accept", map[string]any{}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, accepted)
	if accepted["status"] != "accepted" || accepted["orderId"] == "" {
		t.Fatalf("RFQ did not execute through the exchange: %v", accepted)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/exchange/rfqs", rfqInput, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != rfq["id"] || replay["status"] != "accepted" {
		t.Fatalf("RFQ replay did not return the accepted request: %v", replay)
	}

	for _, strategy := range []string{"vwap", "pov", "adaptive", "basis"} {
		input := map[string]any{
			"market": "BTC-USD", "side": "buy", "orderType": strategy, "quantityAtomic": "200000",
			"twapSlices": 2, "twapIntervalSeconds": 60, "clientOrderId": strategy + "-" + uuid.NewString(),
		}
		if strategy == "pov" {
			input["participationBps"] = 100
		}
		if strategy == "adaptive" {
			input["maxSlippageBps"] = 100
		}
		status, parent := system.request(t, http.MethodPost, "/v1/exchange/orders", input, system.token, nil)
		requireStatus(t, http.StatusCreated, status, parent)
		remaining, _ := strconv.ParseUint(parent["remainingAtomic"].(string), 10, 64)
		if parent["orderType"] != strategy || remaining > 200000 || remaining < 100000 || strategy != "vwap" && remaining == 200000 {
			t.Fatalf("%s first child execution mismatch: %v", strategy, parent)
		}
		var children int
		if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM exchange_orders WHERE parent_order_id=$1`, parent["id"]).Scan(&children); err != nil {
			t.Fatal(err)
		}
		if children != 1 {
			t.Fatalf("%s did not persist exactly one child: %d", strategy, children)
		}
	}
}

func uint64String(value uint64) string {
	return strconv.FormatUint(value, 10)
}

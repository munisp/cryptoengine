package tests

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
)

const rampTestSecret = "ramp-test-secret"

type liveRampHarness struct {
	server     *httptest.Server
	quotes     atomic.Int64
	executions atomic.Int64
}

func newLiveRampHarness(t *testing.T) *liveRampHarness {
	t.Helper()
	harness := &liveRampHarness{}
	harness.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer live-test-token" {
			t.Errorf("provider authorization was not forwarded")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/ramp/quotes":
			var input adapters.RampQuoteRequest
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode quote request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reference := fmt.Sprintf("live-quote-%d", harness.quotes.Add(1))
			vendor := input.FundingMinor / 100
			platform := input.FundingMinor * 3 / 100
			total := vendor + platform + 250
			_ = json.NewEncoder(w).Encode(adapters.RampQuote{
				ProviderQuoteReference: reference, VendorFeeMinor: vendor, PlatformFeeMinor: platform,
				NetworkFeeMinor: 250, TotalFeeMinor: total, PayoutMinor: input.FundingMinor - total,
			})
		case "/v1/ramp/conversions":
			var input adapters.RampExecuteRequest
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Errorf("decode execution request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if input.IdempotencyKey == "" || r.Header.Get("Idempotency-Key") != input.IdempotencyKey {
				t.Errorf("provider idempotency key mismatch")
			}
			reference := fmt.Sprintf("live-execution-%d", harness.executions.Add(1))
			_ = json.NewEncoder(w).Encode(adapters.RampExecution{
				ProviderReference: reference, SettlementReference: "untrusted-provider-evidence", Status: "completed",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(harness.server.Close)
	return harness
}

func configureLiveRamp(system *testSystem, harness *liveRampHarness) {
	system.ledger.SetRampRouter(adapters.NewRampRouter(
		adapters.NewHTTPRamp("live-test", harness.server.URL, "live-test-token"),
	))
}

func createRampQuote(t *testing.T, system *testSystem, funding uint64) map[string]any {
	t.Helper()
	status, quote := system.request(t, http.MethodPost, "/v1/quotes", map[string]any{
		"asset": "USDC", "network": "ethereum", "fundingAmountMinor": strconv.FormatUint(funding, 10),
	}, system.token, nil)
	if status != http.StatusCreated {
		t.Fatalf("create live quote: %d %v", status, quote)
	}
	if quote["provider"] != "live-test" || quote["providerMode"] != "live" ||
		quote["candidateCount"] != float64(1) || quote["routingStrategy"] != "best_total_fee" || quote["providerQuoteReference"] == "" {
		t.Fatalf("live quote routing evidence: %v", quote)
	}
	return quote
}

func executeRampConversion(t *testing.T, system *testSystem, quote map[string]any, key string) (int, map[string]any, map[string]any) {
	t.Helper()
	input := map[string]any{
		"quoteId": quote["id"], "destinationAddress": "0x1111111111111111111111111111111111111111",
		"idempotencyKey": key,
	}
	status, conversion := system.request(t, http.MethodPost, "/v1/conversions", input, system.token, nil)
	return status, conversion, input
}

func sendRampEvent(t *testing.T, system *testSystem, event map[string]any, secret string) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	headers := map[string]string{"X-Anytime-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))}
	return system.request(t, http.MethodPost, "/v1/providers/ramp/webhook", event, "", headers)
}

func currentRampCash(t *testing.T, system *testSystem) uint64 {
	t.Helper()
	accounts, err := system.ledger.Accounts(context.Background(), "00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	for _, account := range accounts {
		if account.Kind == "user_cash" {
			value, err := strconv.ParseUint(account.BalanceMinor, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return value
		}
	}
	t.Fatal("user cash account not found")
	return 0
}

func rampLedgerState(t *testing.T, system *testSystem, conversionID string) (string, string, int) {
	t.Helper()
	var status, transactionID string
	var entries int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT t.status,t.id::text,count(e.id)::int
		FROM conversions c JOIN ledger_transactions t ON t.id=c.ledger_transaction_id
		LEFT JOIN ledger_entries e ON e.transaction_id=t.id
		WHERE c.id=$1 GROUP BY t.status,t.id`, conversionID).Scan(&status, &transactionID, &entries); err != nil {
		t.Fatal(err)
	}
	return status, transactionID, entries
}

func rampOutboxCount(t *testing.T, system *testSystem, eventType, aggregateID string) int {
	t.Helper()
	var count int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM outbox_events
		WHERE event_type=$1 AND aggregate_id=$2`, eventType, aggregateID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestLiveRampPendingCompletionAndExactlyOnceCallbacks(t *testing.T) {
	system := newTestSystem(t)
	provider := newLiveRampHarness(t)
	configureLiveRamp(system, provider)
	openingCash := currentRampCash(t, system)
	quote := createRampQuote(t, system, 10_000)
	key := "live-complete-" + uuid.NewString()
	status, conversion, input := executeRampConversion(t, system, quote, key)
	if status != http.StatusCreated || conversion["status"] != "pending" || conversion["settlementReference"] != "" {
		t.Fatalf("live conversion did not start pending: %d %v", status, conversion)
	}
	if conversion["provider"] != "live-test" || conversion["providerMode"] != "live" || conversion["routingStrategy"] != "best_total_fee" {
		t.Fatalf("live conversion routing evidence: %v", conversion)
	}
	if got := currentRampCash(t, system); got != openingCash-10_000 {
		t.Fatalf("pending cash was not reserved: opening=%d current=%d", openingCash, got)
	}
	ledgerStatus, transactionID, entries := rampLedgerState(t, system, conversion["id"].(string))
	if ledgerStatus != "pending" || entries != 5 {
		t.Fatalf("unexpected pending ledger state: status=%s entries=%d", ledgerStatus, entries)
	}

	status, replay := system.request(t, http.MethodPost, "/v1/conversions", input, system.token, nil)
	if status != http.StatusCreated || replay["id"] != conversion["id"] || provider.executions.Load() != 1 {
		t.Fatalf("conversion replay executed again: status=%d replay=%v executions=%d", status, replay, provider.executions.Load())
	}
	_, _, entries = rampLedgerState(t, system, conversion["id"].(string))
	if entries != 5 {
		t.Fatalf("conversion replay duplicated entries: %d", entries)
	}

	completedEvent := map[string]any{
		"eventId": "ramp-complete-" + uuid.NewString(), "conversionId": conversion["id"],
		"providerReference": conversion["providerReference"], "outcome": "completed", "settlementReference": "settlement-live-001",
	}
	status, _ = sendRampEvent(t, system, completedEvent, "wrong-secret")
	if status != http.StatusUnauthorized {
		t.Fatalf("invalid ramp signature accepted: %d", status)
	}
	mismatch := map[string]any{
		"eventId": "ramp-mismatch-" + uuid.NewString(), "conversionId": conversion["id"],
		"providerReference": "different-provider-reference", "outcome": "completed", "settlementReference": "settlement-live-002",
	}
	status, _ = sendRampEvent(t, system, mismatch, rampTestSecret)
	if status != http.StatusBadRequest {
		t.Fatalf("provider reference mismatch accepted: %d", status)
	}
	simulated := map[string]any{
		"eventId": "ramp-simulated-" + uuid.NewString(), "conversionId": conversion["id"],
		"providerReference": conversion["providerReference"], "outcome": "completed", "settlementReference": "SiMuLaTeD:not-live",
	}
	status, response := sendRampEvent(t, system, simulated, rampTestSecret)
	if status != http.StatusBadRequest || response["error"].(map[string]any)["code"] != "invalid_settlement" {
		t.Fatalf("simulated live settlement accepted: %d %v", status, response)
	}

	status, response = sendRampEvent(t, system, completedEvent, rampTestSecret)
	if status != http.StatusOK || response["status"] != "completed" {
		t.Fatalf("signed completion failed: %d %v", status, response)
	}
	ledgerStatus, _, entries = rampLedgerState(t, system, conversion["id"].(string))
	if ledgerStatus != "posted" || entries != 5 {
		t.Fatalf("completion did not post original entries once: status=%s entries=%d", ledgerStatus, entries)
	}
	if got := currentRampCash(t, system); got != openingCash-10_000 {
		t.Fatalf("completion changed reserved cash unexpectedly: %d", got)
	}
	var storedSettlement string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT settlement_reference FROM conversions WHERE id=$1`,
		conversion["id"]).Scan(&storedSettlement); err != nil || storedSettlement != "settlement-live-001" {
		t.Fatalf("settlement evidence not persisted: %q err=%v", storedSettlement, err)
	}

	status, _ = sendRampEvent(t, system, completedEvent, rampTestSecret)
	if status != http.StatusOK {
		t.Fatalf("duplicate completion rejected: %d", status)
	}
	conflict := map[string]any{
		"eventId": completedEvent["eventId"], "conversionId": conversion["id"],
		"providerReference": conversion["providerReference"], "outcome": "completed", "settlementReference": "different-evidence",
	}
	status, response = sendRampEvent(t, system, conflict, rampTestSecret)
	if status != http.StatusBadRequest || response["error"].(map[string]any)["code"] != "idempotency_conflict" {
		t.Fatalf("event payload conflict accepted: %d %v", status, response)
	}
	terminalReplay := map[string]any{
		"eventId": "ramp-terminal-replay-" + uuid.NewString(), "conversionId": conversion["id"],
		"providerReference": conversion["providerReference"], "outcome": "completed", "settlementReference": "settlement-live-001",
	}
	status, _ = sendRampEvent(t, system, terminalReplay, rampTestSecret)
	if status != http.StatusOK {
		t.Fatalf("terminal state replay rejected: %d", status)
	}
	_, _, entries = rampLedgerState(t, system, conversion["id"].(string))
	if entries != 5 || rampOutboxCount(t, system, "ledger.posted", transactionID) != 1 ||
		rampOutboxCount(t, system, "conversion.completed", conversion["id"].(string)) != 1 {
		t.Fatalf("callback replays duplicated financial effects: entries=%d", entries)
	}
}

func TestLiveRampFailureReleasesFullReservationAndRejectsOppositeOutcome(t *testing.T) {
	system := newTestSystem(t)
	provider := newLiveRampHarness(t)
	configureLiveRamp(system, provider)
	openingCash := currentRampCash(t, system)
	quote := createRampQuote(t, system, openingCash)
	status, conversion, _ := executeRampConversion(t, system, quote, "live-failure-"+uuid.NewString())
	if status != http.StatusCreated || conversion["status"] != "pending" {
		t.Fatalf("full-balance conversion failed: %d %v", status, conversion)
	}
	if got := currentRampCash(t, system); got != 0 {
		t.Fatalf("full pending reservation left spendable cash: %d", got)
	}

	otherQuote := createRampQuote(t, system, 10_000)
	status, response, _ := executeRampConversion(t, system, otherQuote, "live-reservation-check-"+uuid.NewString())
	if status != http.StatusConflict || response["error"].(map[string]any)["code"] != "insufficient_funds" {
		t.Fatalf("pending reservation was spendable: %d %v", status, response)
	}
	if provider.executions.Load() != 1 {
		t.Fatalf("insufficient conversion reached provider: %d", provider.executions.Load())
	}

	failedEvent := map[string]any{
		"eventId": "ramp-failed-" + uuid.NewString(), "conversionId": conversion["id"],
		"providerReference": conversion["providerReference"], "outcome": "failed", "failureCode": "provider_declined",
	}
	status, response = sendRampEvent(t, system, failedEvent, rampTestSecret)
	if status != http.StatusOK || response["status"] != "failed" {
		t.Fatalf("signed failure failed: %d %v", status, response)
	}
	if got := currentRampCash(t, system); got != openingCash {
		t.Fatalf("failure did not restore exact reservation: opening=%d current=%d", openingCash, got)
	}
	ledgerStatus, transactionID, entries := rampLedgerState(t, system, conversion["id"].(string))
	if ledgerStatus != "reversed" || entries != 10 {
		t.Fatalf("failure did not append exact offsets: status=%s entries=%d", ledgerStatus, entries)
	}

	status, _ = sendRampEvent(t, system, failedEvent, rampTestSecret)
	if status != http.StatusOK {
		t.Fatalf("duplicate failure rejected: %d", status)
	}
	opposite := map[string]any{
		"eventId": "ramp-opposite-" + uuid.NewString(), "conversionId": conversion["id"],
		"providerReference": conversion["providerReference"], "outcome": "completed", "settlementReference": "late-settlement",
	}
	status, _ = sendRampEvent(t, system, opposite, rampTestSecret)
	if status != http.StatusBadRequest {
		t.Fatalf("opposite terminal outcome accepted: %d", status)
	}
	_, _, entries = rampLedgerState(t, system, conversion["id"].(string))
	if entries != 10 || currentRampCash(t, system) != openingCash ||
		rampOutboxCount(t, system, "conversion.failed", conversion["id"].(string)) != 1 ||
		rampOutboxCount(t, system, "ledger.posted", transactionID) != 0 {
		t.Fatalf("failure replay changed financial effects: entries=%d", entries)
	}
}

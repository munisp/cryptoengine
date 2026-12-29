package tests

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/business"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/httpapi"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/whatsapp"
)

func openAndSettleCheckout(t *testing.T, system *testSystem, amount string) map[string]any {
	t.Helper()
	status, checkout := system.request(t, http.MethodPost, "/v1/checkouts", map[string]any{
		"asset": "USDC", "network": "ethereum", "amountMinor": amount,
		"depositAddress": "0x1111111111111111111111111111111111111111",
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, checkout)
	status, settled := system.request(t, http.MethodPost, "/v1/checkouts/"+checkout["id"].(string)+"/sandbox-settle", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, settled)
	return settled
}

func TestMerchantRefundRoundingReplayAndAccounting(t *testing.T) {
	system := newTestSystem(t)
	opening := cashBalance(t, system)
	checkout := openAndSettleCheckout(t, system, "10001")
	if got := cashBalance(t, system); got != opening+9900 {
		t.Fatalf("settlement cash mismatch: got=%d", got)
	}
	checkoutID := checkout["id"].(string)
	inputs := []map[string]any{
		{"checkoutId": checkoutID, "amountMinor": "3333", "reason": "First partial return", "idempotencyKey": "refund-one-" + uuid.NewString()},
		{"checkoutId": checkoutID, "amountMinor": "3333", "reason": "Second partial return", "idempotencyKey": "refund-two-" + uuid.NewString()},
		{"checkoutId": checkoutID, "amountMinor": "3335", "reason": "Final remaining return", "idempotencyKey": "refund-three-" + uuid.NewString()},
	}
	wantRebates := []string{"33", "34", "34"}
	wantNet := []string{"3300", "3299", "3301"}
	wantBalances := []uint64{opening + 6600, opening + 3301, opening}
	var firstID string
	for index, input := range inputs {
		status, refund := system.request(t, http.MethodPost, "/v1/refunds", input, system.token, nil)
		requireStatus(t, http.StatusCreated, status, refund)
		if refund["status"] != "completed" || refund["providerMode"] != "simulator" ||
			refund["feeRebateMinor"] != wantRebates[index] || refund["netMinor"] != wantNet[index] ||
			!strings.HasPrefix(refund["settlementReference"].(string), "simulated:") {
			t.Fatalf("refund %d arithmetic or settlement mismatch: %v", index, refund)
		}
		if got := cashBalance(t, system); got != wantBalances[index] {
			t.Fatalf("refund %d cash mismatch: got=%d want=%d", index, got, wantBalances[index])
		}
		if index == 0 {
			firstID = refund["id"].(string)
		}
	}
	status, replay := system.request(t, http.MethodPost, "/v1/refunds", inputs[0], system.token, nil)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != firstID || cashBalance(t, system) != opening {
		t.Fatal("refund replay changed cash or created another refund")
	}
	conflict := map[string]any{"checkoutId": checkoutID, "amountMinor": "3332", "reason": "First partial return", "idempotencyKey": inputs[0]["idempotencyKey"]}
	status, conflictBody := system.request(t, http.MethodPost, "/v1/refunds", conflict, system.token, nil)
	requireStatus(t, http.StatusBadRequest, status, conflictBody)
	if conflictBody["error"].(map[string]any)["code"] != "idempotency_conflict" {
		t.Fatalf("changed refund instructions were accepted: %v", conflictBody)
	}
	status, excess := system.request(t, http.MethodPost, "/v1/refunds", map[string]any{
		"checkoutId": checkoutID, "amountMinor": "1", "reason": "Excess", "idempotencyKey": "refund-excess-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusBadRequest, status, excess)
	if excess["error"].(map[string]any)["code"] != "conflict" {
		t.Fatalf("refund against a fully refunded checkout was not rejected: %v", excess)
	}
	status, list := system.request(t, http.MethodGet, "/v1/refunds", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, list)
	if len(responseItems(t, list)) != 3 {
		t.Fatalf("refund register mismatch: %v", list)
	}
	status, checkouts := system.request(t, http.MethodGet, "/v1/checkouts", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, checkouts)
	for _, raw := range responseItems(t, checkouts) {
		item := raw.(map[string]any)
		if item["id"] == checkoutID && (item["status"] != "refunded" || item["refundedAmountMinor"] != "10001") {
			t.Fatalf("full refund checkout state mismatch: %v", item)
		}
	}
	var entries int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM ledger_entries e
		JOIN ledger_transactions t ON t.id=e.transaction_id WHERE t.kind='merchant_refund'`).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 9 {
		t.Fatalf("refund entries were duplicated or unbalanced: got=%d want=9", entries)
	}
}

func liveCheckoutCallback(t *testing.T, url, secret string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	req, err := http.NewRequest(http.MethodPost, url+"/v1/providers/checkout/webhook", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Anytime-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, body
}

func TestLiveRefundPendingCallbacksAndFailureRelease(t *testing.T) {
	system := newTestSystem(t)
	const providerName = "integration-checkout"
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/checkout/refunds" || r.Header.Get("Authorization") != "Bearer checkout-token" || r.Header.Get("Idempotency-Key") == "" {
			t.Errorf("provider request metadata mismatch: path=%s headers=%v", r.URL.Path, r.Header)
		}
		var input adapters.CheckoutRefundRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"providerReference": "provider-refund-" + input.RefundID,
			"status":            "completed", "settlementReference": "provider-claims-completion",
		})
	}))
	defer provider.Close()
	adapter := adapters.NewHTTPCheckoutRefund(providerName, provider.URL, "checkout-token")
	service := business.NewService(system.db.Pool, "live", adapter)
	const userID = "00000000-0000-4000-8000-000000000001"
	ctx := context.Background()
	checkout, err := service.CreateCheckout(ctx, userID, domain.CheckoutRequest{
		Asset: "USDC", Network: "ethereum", AmountMinor: 10_000,
		DepositAddress: "0x1111111111111111111111111111111111111111",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SettleCheckout(ctx, checkout.ID, "live-checkout-settled-"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	settledBalance := cashBalance(t, system)
	input := domain.RefundRequest{CheckoutID: checkout.ID, AmountMinor: 10_000, Reason: "Live customer return", IdempotencyKey: "live-refund-" + uuid.NewString()}
	refund, err := service.CreateRefund(ctx, userID, input)
	if err != nil {
		t.Fatal(err)
	}
	if refund.Status != "pending" || refund.SettlementReference != "" || refund.ProviderMode != "live" {
		t.Fatalf("provider could mark its own refund complete: %v", refund)
	}
	if got := cashBalance(t, system); got != settledBalance-9900 {
		t.Fatalf("pending refund did not reserve net cash: got=%d want=%d", got, settledBalance-9900)
	}
	replay, err := service.CreateRefund(ctx, userID, input)
	if err != nil || replay.ID != refund.ID || calls.Load() != 1 {
		t.Fatalf("live refund replay executed twice: replay=%v calls=%d err=%v", replay, calls.Load(), err)
	}
	second := input
	second.IdempotencyKey = "live-refund-second-" + uuid.NewString()
	second.AmountMinor = 1
	if _, err := service.CreateRefund(ctx, userID, second); err == nil || !strings.Contains(err.Error(), "awaiting provider settlement") {
		t.Fatalf("parallel pending refunds were not serialized: %v", err)
	}

	const secret = "live-checkout-webhook-test"
	cfg := platform.Config{Environment: "sandbox", JWTSecret: "integration-secret", CheckoutWebhookSecret: secret, WebAuthnRPID: "localhost"}
	handler := httpapi.NewServer(cfg, system.db.Pool, system.auth, system.ledger, whatsapp.NewService(system.db.Pool, system.ledger, cfg))
	handler.SetPlatformServices(httpapi.PlatformServices{Business: service})
	callbackAPI := httptest.NewServer(handler.Routes())
	defer callbackAPI.Close()
	event := map[string]any{
		"eventId": "refund-event-" + uuid.NewString(), "eventType": "checkout.refund", "refundId": refund.ID,
		"providerReference": refund.ProviderReference, "outcome": "completed", "settlementReference": "simulated:not-live",
	}
	status, body := liveCheckoutCallback(t, callbackAPI.URL, secret, event)
	requireStatus(t, http.StatusBadRequest, status, body)
	event["settlementReference"] = "provider-settlement-001"
	status, body = liveCheckoutCallback(t, callbackAPI.URL, secret, event)
	requireStatus(t, http.StatusOK, status, body)
	if body["status"] != "completed" || cashBalance(t, system) != settledBalance-9900 {
		t.Fatalf("signed completion mismatch: %v balance=%d", body, cashBalance(t, system))
	}
	status, body = liveCheckoutCallback(t, callbackAPI.URL, secret, event)
	requireStatus(t, http.StatusOK, status, body)
	var completedEvents, originalEntries int
	if err := system.db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='merchant.refund.completed'),
		(SELECT count(*) FROM ledger_entries e JOIN merchant_refunds r ON r.ledger_transaction_id=e.transaction_id WHERE r.id=$1)`, refund.ID).
		Scan(&completedEvents, &originalEntries); err != nil {
		t.Fatal(err)
	}
	if completedEvents != 1 || originalEntries != 3 {
		t.Fatalf("completion was not exactly once: events=%d entries=%d", completedEvents, originalEntries)
	}
	event["outcome"] = "failed"
	event["eventId"] = "opposite-" + uuid.NewString()
	status, _ = liveCheckoutCallback(t, callbackAPI.URL, secret, event)
	if status != http.StatusBadRequest {
		t.Fatalf("opposite terminal refund outcome was accepted: %d", status)
	}

	failedCheckout, err := service.CreateCheckout(ctx, userID, domain.CheckoutRequest{
		Asset: "USDC", Network: "ethereum", AmountMinor: 10_000,
		DepositAddress: "0x1111111111111111111111111111111111111111",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SettleCheckout(ctx, failedCheckout.ID, "live-checkout-settled-"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	beforeFailedRefund := cashBalance(t, system)
	failedInput := domain.RefundRequest{CheckoutID: failedCheckout.ID, AmountMinor: 10_000, Reason: "Provider rejected return", IdempotencyKey: "failed-refund-" + uuid.NewString()}
	failedRefund, err := service.CreateRefund(ctx, userID, failedInput)
	if err != nil {
		t.Fatal(err)
	}
	if got := cashBalance(t, system); got != beforeFailedRefund-9900 {
		t.Fatalf("second pending reservation mismatch: got=%d", got)
	}
	failedEvent := map[string]any{
		"eventId": "failed-refund-event-" + uuid.NewString(), "eventType": "checkout.refund", "refundId": failedRefund.ID,
		"providerReference": failedRefund.ProviderReference, "outcome": "failed", "failureCode": "R01",
	}
	status, body = liveCheckoutCallback(t, callbackAPI.URL, secret, failedEvent)
	requireStatus(t, http.StatusOK, status, body)
	if body["status"] != "failed" || cashBalance(t, system) != beforeFailedRefund {
		t.Fatalf("failed refund did not release the exact reservation: %v balance=%d", body, cashBalance(t, system))
	}
	status, body = liveCheckoutCallback(t, callbackAPI.URL, secret, failedEvent)
	requireStatus(t, http.StatusOK, status, body)
	var failedEntries int
	if err := system.db.Pool.QueryRow(ctx, `SELECT count(*) FROM ledger_entries e
		JOIN merchant_refunds r ON r.ledger_transaction_id=e.transaction_id WHERE r.id=$1`, failedRefund.ID).Scan(&failedEntries); err != nil {
		t.Fatal(err)
	}
	if failedEntries != 6 {
		t.Fatalf("failure did not append exactly three offsets: entries=%d", failedEntries)
	}
}

func issueClearedAuthorization(t *testing.T, system *testSystem, cardID, key string, amount string) map[string]any {
	t.Helper()
	input := map[string]any{
		"merchantName": "Lifecycle Stores", "merchantCategory": "5411", "amountMinor": amount,
		"online": true, "idempotencyKey": key,
	}
	status, authorization := system.request(t, http.MethodPost, "/v1/cards/"+cardID+"/authorizations", input, system.token, nil)
	requireStatus(t, http.StatusCreated, status, authorization)
	status, finalized := system.request(t, http.MethodPost, "/v1/ops/cards/authorizations/"+authorization["id"].(string)+"/finalize", map[string]any{"outcome": "cleared"}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, finalized)
	authorization["status"] = "cleared"
	return authorization
}

func fetchAccountingCSV(t *testing.T, system *testSystem, query string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, system.server.URL+"/v1/accounting/export"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+system.token)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header.Get("Content-Type"), string(raw)
}

func TestDisputesPayoutsAndAccountingExport(t *testing.T) {
	system := newTestSystem(t)
	opening := cashBalance(t, system)
	status, card := system.request(t, http.MethodPost, "/v1/cards", map[string]any{
		"kind": "virtual", "network": "visa", "spendLimitMinor": "10000", "dailyLimitMinor": "20000", "idempotencyKey": "dispute-card-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, card)
	cardID := card["id"].(string)
	authorization := issueClearedAuthorization(t, system, cardID, "dispute-auth-one-"+uuid.NewString(), "5000")
	if got := cashBalance(t, system); got != opening-5000 {
		t.Fatalf("cleared card balance mismatch: %d", got)
	}
	disputeInput := map[string]any{
		"authorizationId": authorization["id"], "amountMinor": "2000", "reason": "Partial goods not received",
		"provisionalCredit": true, "idempotencyKey": "dispute-one-" + uuid.NewString(),
	}
	status, dispute := system.request(t, http.MethodPost, "/v1/card-disputes", disputeInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, dispute)
	if dispute["status"] != "open" || cashBalance(t, system) != opening-3000 {
		t.Fatalf("provisional credit mismatch: %v balance=%d", dispute, cashBalance(t, system))
	}
	status, replay := system.request(t, http.MethodPost, "/v1/card-disputes", disputeInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != dispute["id"] || cashBalance(t, system) != opening-3000 {
		t.Fatal("dispute replay duplicated provisional credit")
	}
	status, lost := system.request(t, http.MethodPost, "/v1/ops/cards/disputes/"+dispute["id"].(string)+"/resolve", map[string]any{"outcome": "lost"}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, lost)
	if lost["status"] != "lost" || cashBalance(t, system) != opening-5000 {
		t.Fatalf("lost dispute reversal mismatch: %v balance=%d", lost, cashBalance(t, system))
	}
	status, duplicateAuth := system.request(t, http.MethodPost, "/v1/card-disputes", map[string]any{
		"authorizationId": authorization["id"], "amountMinor": "100", "reason": "Second dispute", "provisionalCredit": false, "idempotencyKey": "dispute-duplicate-" + uuid.NewString(),
	}, system.token, nil)
	requireStatus(t, http.StatusBadRequest, status, duplicateAuth)
	if duplicateAuth["error"].(map[string]any)["code"] != "dispute_exists" {
		t.Fatalf("second dispute for one authorization was accepted: %v", duplicateAuth)
	}

	secondAuthorization := issueClearedAuthorization(t, system, cardID, "dispute-auth-two-"+uuid.NewString(), "1000")
	secondInput := map[string]any{
		"authorizationId": secondAuthorization["id"], "amountMinor": "1000", "reason": "Duplicate card charge",
		"provisionalCredit": true, "idempotencyKey": "dispute-two-" + uuid.NewString(),
	}
	status, secondDispute := system.request(t, http.MethodPost, "/v1/card-disputes", secondInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, secondDispute)
	accountID := openBankAccount(t, system)
	available := cashBalance(t, system)
	payoutInput := map[string]any{
		"bankAccountId": accountID, "rail": "ach", "counterpartyName": "Kemi Adams",
		"counterpartyAccountRef": "sandbox-payout-001", "amountMinor": strconv.FormatUint(available, 10),
		"idempotencyKey": "payout-lifecycle-" + uuid.NewString(),
	}
	status, payout := system.request(t, http.MethodPost, "/v1/payouts", payoutInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, payout)
	if payout["direction"] != "push" || payout["earlyAvailable"] != false || cashBalance(t, system) != 0 {
		t.Fatalf("payout did not reserve all available cash: %v balance=%d", payout, cashBalance(t, system))
	}
	status, unresolved := system.request(t, http.MethodPost, "/v1/ops/cards/disputes/"+secondDispute["id"].(string)+"/resolve", map[string]any{"outcome": "lost"}, system.token, staffHeaders)
	requireStatus(t, http.StatusConflict, status, unresolved)
	if unresolved["error"].(map[string]any)["code"] != "insufficient_funds" {
		t.Fatalf("negative provisional-credit reversal was allowed: %v", unresolved)
	}
	status, returned := system.request(t, http.MethodPost, "/v1/bank/transfers/"+payout["id"].(string)+"/sandbox-result", map[string]any{"outcome": "returned", "failureCode": "R01"}, system.token, nil)
	requireStatus(t, http.StatusOK, status, returned)
	if cashBalance(t, system) != available {
		t.Fatalf("payout return did not restore funds: got=%d want=%d", cashBalance(t, system), available)
	}
	status, resolved := system.request(t, http.MethodPost, "/v1/ops/cards/disputes/"+secondDispute["id"].(string)+"/resolve", map[string]any{"outcome": "lost"}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, resolved)
	if cashBalance(t, system) != opening-6000 {
		t.Fatalf("second dispute reversal mismatch: got=%d want=%d", cashBalance(t, system), opening-6000)
	}
	status, payoutReplay := system.request(t, http.MethodPost, "/v1/payouts", payoutInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, payoutReplay)
	if payoutReplay["id"] != payout["id"] || payoutReplay["status"] != "returned" {
		t.Fatalf("payout replay did not reuse transfer lifecycle: %v", payoutReplay)
	}
	status, payouts := system.request(t, http.MethodGet, "/v1/payouts", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, payouts)
	if len(responseItems(t, payouts)) != 1 {
		t.Fatalf("payout register mismatch: %v", payouts)
	}

	statusCode, contentType, raw := fetchAccountingCSV(t, system, "")
	if statusCode != http.StatusOK || !strings.HasPrefix(contentType, "text/csv") {
		t.Fatalf("accounting export response mismatch: status=%d type=%s body=%s", statusCode, contentType, raw)
	}
	records, err := csv.NewReader(strings.NewReader(raw)).ReadAll()
	if err != nil || len(records) < 2 {
		t.Fatalf("invalid accounting CSV: records=%d err=%v", len(records), err)
	}
	balances := map[string]int64{}
	kinds := map[string]bool{}
	for _, record := range records[1:] {
		if len(record) != 12 {
			t.Fatalf("unexpected accounting row: %v", record)
		}
		amount, err := strconv.ParseInt(record[11], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if record[10] == "credit" {
			amount = -amount
		}
		balances[record[0]] += amount
		kinds[record[2]] = true
	}
	for id, balance := range balances {
		if balance != 0 {
			t.Fatalf("exported transaction %s is not balanced: %d", id, balance)
		}
	}
	if !kinds["card_dispute_provisional_credit"] || !kinds["bank_ach_push_reserve"] {
		t.Fatalf("export omitted lifecycle ledger records: %v", kinds)
	}
	statusCode, _, future := fetchAccountingCSV(t, system, "?from=2999-01-01")
	if statusCode != http.StatusOK || len(strings.Split(strings.TrimSpace(future), "\n")) != 1 {
		t.Fatalf("date-filtered export should contain only the header: status=%d body=%s", statusCode, future)
	}
	statusCode, _, invalid := fetchAccountingCSV(t, system, "?from=2026-02-01&to=2026-01-01")
	if statusCode != http.StatusBadRequest || !strings.Contains(invalid, "end bound") {
		t.Fatalf("invalid accounting date range was accepted: %d %s", statusCode, invalid)
	}
}

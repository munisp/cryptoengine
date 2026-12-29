package tests

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/business"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/reconciliation"
)

var staffHeaders = map[string]string{"X-Step-Up-Verified": "true"}

func requireStatus(t *testing.T, want, got int, body map[string]any) {
	t.Helper()
	if got != want {
		t.Fatalf("unexpected HTTP status: want=%d got=%d body=%v", want, got, body)
	}
}

func responseItems(t *testing.T, body map[string]any) []any {
	t.Helper()
	items, ok := body["items"].([]any)
	if !ok {
		t.Fatalf("response has no items array: %v", body)
	}
	return items
}

func cashBalance(t *testing.T, system *testSystem) uint64 {
	t.Helper()
	status, body := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, body)
	for _, raw := range body["accounts"].([]any) {
		account := raw.(map[string]any)
		if account["kind"] == "user_cash" {
			value, err := strconv.ParseUint(account["balanceMinor"].(string), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return value
		}
	}
	t.Fatal("customer cash account not found")
	return 0
}

func openBankAccount(t *testing.T, system *testSystem) string {
	t.Helper()
	status, account := system.request(t, http.MethodPost, "/v1/bank/accounts", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, account)
	return account["id"].(string)
}

func transferInput(accountID, key, direction string, amount uint64, early bool) map[string]any {
	return map[string]any{
		"bankAccountId": accountID, "rail": "ach", "direction": direction,
		"counterpartyName": "Kemi Adams", "counterpartyAccountRef": "sandbox-counterparty-001",
		"amountMinor": strconv.FormatUint(amount, 10), "idempotencyKey": key, "earlyAvailable": early,
	}
}

func TestBankTransferLifecycleAndAvailability(t *testing.T) {
	system := newTestSystem(t)
	accountID := openBankAccount(t, system)
	opening := cashBalance(t, system)

	pushInput := transferInput(accountID, "push-"+uuid.NewString(), "push", 10_000, false)
	status, push := system.request(t, http.MethodPost, "/v1/bank/transfers", pushInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, push)
	if push["status"] != "initiated" || push["providerMode"] != "simulator" {
		t.Fatalf("unexpected push initiation: %v", push)
	}
	if got := cashBalance(t, system); got != opening-10_000 {
		t.Fatalf("push reservation mismatch: got=%d want=%d", got, opening-10_000)
	}
	status, settled := system.request(t, http.MethodPost, "/v1/bank/transfers/"+push["id"].(string)+"/sandbox-result", map[string]any{"outcome": "settled"}, system.token, nil)
	requireStatus(t, http.StatusOK, status, settled)
	if settled["status"] != "settled" {
		t.Fatalf("push did not settle: %v", settled)
	}

	pullInput := transferInput(accountID, "pull-"+uuid.NewString(), "pull", 20_000, false)
	status, pull := system.request(t, http.MethodPost, "/v1/bank/transfers", pullInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, pull)
	if got := cashBalance(t, system); got != opening-10_000 {
		t.Fatalf("pending ACH pull changed available funds: got=%d", got)
	}
	status, _ = system.request(t, http.MethodPost, "/v1/bank/transfers/"+pull["id"].(string)+"/sandbox-result", map[string]any{"outcome": "settled"}, system.token, nil)
	requireStatus(t, http.StatusOK, status, settled)
	if got := cashBalance(t, system); got != opening+10_000 {
		t.Fatalf("settled ACH pull was not made available: got=%d want=%d", got, opening+10_000)
	}

	earlyInput := transferInput(accountID, "early-"+uuid.NewString(), "pull", 30_000, true)
	status, early := system.request(t, http.MethodPost, "/v1/bank/transfers", earlyInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, early)
	if got := cashBalance(t, system); got != opening+40_000 {
		t.Fatalf("early availability was not posted: got=%d want=%d", got, opening+40_000)
	}
	status, returned := system.request(t, http.MethodPost, "/v1/bank/transfers/"+early["id"].(string)+"/sandbox-result", map[string]any{"outcome": "returned", "failureCode": "R01"}, system.token, nil)
	requireStatus(t, http.StatusOK, status, returned)
	if got := cashBalance(t, system); got != opening+10_000 {
		t.Fatalf("early return did not compensate availability: got=%d want=%d", got, opening+10_000)
	}

	conflicting := transferInput(accountID, pushInput["idempotencyKey"].(string), "push", 10_001, false)
	status, conflict := system.request(t, http.MethodPost, "/v1/bank/transfers", conflicting, system.token, nil)
	requireStatus(t, http.StatusBadRequest, status, conflict)
	if conflict["error"].(map[string]any)["code"] != "idempotency_conflict" {
		t.Fatalf("changed transfer instructions were not rejected: %v", conflict)
	}
}

func TestCardControlsHoldsAndFinalization(t *testing.T) {
	system := newTestSystem(t)
	opening := cashBalance(t, system)
	cardInput := map[string]any{
		"kind": "virtual", "network": "visa", "spendLimitMinor": "10000",
		"dailyLimitMinor": "20000", "idempotencyKey": "card-" + uuid.NewString(),
	}
	status, card := system.request(t, http.MethodPost, "/v1/cards", cardInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, card)
	cardID := card["id"].(string)
	if card["status"] != "active" || card["last4"] == "" {
		t.Fatalf("card was not issued correctly: %v", card)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/cards", cardInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != cardID {
		t.Fatalf("card replay issued another card: %v", replay)
	}

	authorizationInput := map[string]any{
		"merchantName": "Sandbox Market", "merchantCategory": "5411", "amountMinor": "5000",
		"online": true, "idempotencyKey": "authorization-" + uuid.NewString(),
	}
	status, authorization := system.request(t, http.MethodPost, "/v1/cards/"+cardID+"/authorizations", authorizationInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, authorization)
	if authorization["status"] != "approved" || cashBalance(t, system) != opening-5000 {
		t.Fatalf("approved hold mismatch: %v balance=%d", authorization, cashBalance(t, system))
	}
	status, authReplay := system.request(t, http.MethodPost, "/v1/cards/"+cardID+"/authorizations", authorizationInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, authReplay)
	if authReplay["id"] != authorization["id"] || cashBalance(t, system) != opening-5000 {
		t.Fatal("authorization replay duplicated the hold")
	}

	status, finalized := system.request(t, http.MethodPost, "/v1/ops/cards/authorizations/"+authorization["id"].(string)+"/finalize", map[string]any{"outcome": "reversed"}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, finalized)
	if got := cashBalance(t, system); got != opening {
		t.Fatalf("reversal did not release hold: got=%d want=%d", got, opening)
	}

	controls := map[string]any{
		"status": "active", "spendLimitMinor": "10000", "dailyLimitMinor": "20000",
		"atmEnabled": true, "onlineEnabled": false, "internationalEnabled": false,
	}
	status, updated := system.request(t, http.MethodPatch, "/v1/cards/"+cardID+"/controls", controls, system.token, nil)
	requireStatus(t, http.StatusOK, status, updated)
	declinedInput := map[string]any{
		"merchantName": "Disabled Online Store", "merchantCategory": "5732", "amountMinor": "1000",
		"online": true, "idempotencyKey": "authorization-" + uuid.NewString(),
	}
	status, declined := system.request(t, http.MethodPost, "/v1/cards/"+cardID+"/authorizations", declinedInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, declined)
	if declined["status"] != "declined" || declined["declineReason"] != "online_disabled" {
		t.Fatalf("card control was not enforced: %v", declined)
	}
}

func TestBusinessInvoicesExpensesAndMerchantSettlement(t *testing.T) {
	system := newTestSystem(t)
	opening := cashBalance(t, system)
	due := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)
	status, invoice := system.request(t, http.MethodPost, "/v1/invoices", map[string]any{
		"customerName": "Lagos Retail Ltd", "customerEmail": "accounts@example.com", "taxMinor": "250",
		"recurrence": "monthly", "dueAt": due, "publish": true,
		"items": []any{map[string]any{"description": "Settlement setup", "quantity": 2, "unitAmountMinor": "1250", "amountMinor": "0"}},
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, invoice)
	if invoice["subtotalMinor"] != "2500" || invoice["totalMinor"] != "2750" || invoice["status"] != "open" {
		t.Fatalf("invoice arithmetic or publication failed: %v", invoice)
	}
	invoiceID := invoice["id"].(string)
	status, paid := system.request(t, http.MethodPost, "/v1/invoices/"+invoiceID+"/sandbox-pay", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, paid)
	status, paidReplay := system.request(t, http.MethodPost, "/v1/invoices/"+invoiceID+"/sandbox-pay", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, paidReplay)
	if got := cashBalance(t, system); got != opening+2750 {
		t.Fatalf("invoice payment was not credited exactly once: got=%d", got)
	}
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE invoices SET next_issue_at=now()-interval '1 minute' WHERE id=$1`, invoiceID); err != nil {
		t.Fatal(err)
	}
	created, err := business.NewService(system.db.Pool, "simulator").GenerateRecurring(context.Background())
	if err != nil || created != 1 {
		t.Fatalf("recurring generation: created=%d err=%v", created, err)
	}
	status, invoiceList := system.request(t, http.MethodGet, "/v1/invoices", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, invoiceList)
	if len(responseItems(t, invoiceList)) != 2 {
		t.Fatalf("recurring invoice was not cloned exactly once: %v", invoiceList)
	}

	status, expense := system.request(t, http.MethodPost, "/v1/expenses", map[string]any{
		"merchantName": "Transit Co", "category": "Travel", "amountMinor": "4200", "taxMinor": "200",
		"notes": "Client site visit", "incurredAt": time.Now().UTC().Format(time.RFC3339),
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, expense)
	status, report := system.request(t, http.MethodGet, "/v1/expenses/report", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, report)
	if report["totalMinor"] != "4200" || report["byCategory"].(map[string]any)["travel"] != "4200" {
		t.Fatalf("expense report mismatch: %v", report)
	}

	status, checkout := system.request(t, http.MethodPost, "/v1/checkouts", map[string]any{
		"asset": "USDC", "network": "ethereum", "amountMinor": "10000",
		"depositAddress": "0x1111111111111111111111111111111111111111",
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, checkout)
	if checkout["feeMinor"] != "100" || checkout["netMinor"] != "9900" {
		t.Fatalf("merchant fee arithmetic failed: %v", checkout)
	}
	checkoutID := checkout["id"].(string)
	status, settled := system.request(t, http.MethodPost, "/v1/checkouts/"+checkoutID+"/sandbox-settle", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, settled)
	status, _ = system.request(t, http.MethodPost, "/v1/checkouts/"+checkoutID+"/sandbox-settle", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, settled)
	if got := cashBalance(t, system); got != opening+2750+9900 {
		t.Fatalf("merchant settlement was not posted exactly once: got=%d", got)
	}
}

func TestBranchOTCComplianceAndWalletBroadcast(t *testing.T) {
	system := newTestSystem(t)
	orderInput := map[string]any{
		"branchId":       "00000000-0000-4000-8000-000000000301",
		"customerUserId": "00000000-0000-4000-8000-000000000001",
		"side":           "buy", "asset": "USDC", "network": "ethereum", "cashAmountMinor": "1000001",
		"destinationAddress": "0x1111111111111111111111111111111111111111",
		"idempotencyKey":     "otc-" + uuid.NewString(),
	}
	status, order := system.request(t, http.MethodPost, "/v1/ops/branch/orders", orderInput, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, order)
	var ctrCount int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM compliance_cases WHERE kind='ctr' AND payload->>'otcOrderId'=$1`, order["id"]).Scan(&ctrCount); err != nil {
		t.Fatal(err)
	}
	if ctrCount != 1 {
		t.Fatalf("automatic CTR case count=%d", ctrCount)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/ops/branch/orders", orderInput, system.token, staffHeaders)
	requireStatus(t, http.StatusCreated, status, replay)
	if replay["id"] != order["id"] {
		t.Fatal("OTC replay created another order")
	}

	status, sar := system.request(t, http.MethodPost, "/v1/ops/compliance/cases", map[string]any{
		"userId": "00000000-0000-4000-8000-000000000001", "kind": "sar", "severity": "high", "payload": map[string]any{"reason": "integration test"},
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, sar)
	caseID := sar["id"].(string)
	status, missingEvidence := system.request(t, http.MethodPatch, "/v1/ops/compliance/cases/"+caseID, map[string]any{
		"status": "filed", "decisionReason": "Regulatory report submitted", "filingReference": "", "version": 1,
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusBadRequest, status, missingEvidence)
	if missingEvidence["error"].(map[string]any)["code"] != "filing_evidence_required" {
		t.Fatalf("filing without evidence was accepted: %v", missingEvidence)
	}
	status, filed := system.request(t, http.MethodPatch, "/v1/ops/compliance/cases/"+caseID, map[string]any{
		"status": "filed", "decisionReason": "Regulatory report submitted", "filingReference": "FINCEN-SANDBOX-001", "version": 1,
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusOK, status, filed)
	status, stale := system.request(t, http.MethodPatch, "/v1/ops/compliance/cases/"+caseID, map[string]any{
		"status": "resolved", "decisionReason": "Stale reviewer decision", "filingReference": "FINCEN-SANDBOX-001", "version": 1,
	}, system.token, staffHeaders)
	requireStatus(t, http.StatusBadRequest, status, stale)
	if stale["error"].(map[string]any)["code"] != "version_conflict" {
		t.Fatalf("optimistic review conflict missing: %v", stale)
	}

	status, wallet := system.request(t, http.MethodPost, "/v1/wallets", map[string]any{
		"label": "Operations wallet", "asset": "USDC", "network": "ethereum",
		"address": "0x1111111111111111111111111111111111111111",
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, wallet)
	broadcastInput := map[string]any{"walletId": wallet["id"], "signedPayload": "0x0102030405060708"}
	status, broadcast := system.request(t, http.MethodPost, "/v1/wallet-broadcasts", broadcastInput, system.token, nil)
	requireStatus(t, http.StatusCreated, status, broadcast)
	status, refreshed := system.request(t, http.MethodPost, "/v1/wallet-broadcasts/"+broadcast["id"].(string)+"/refresh", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, refreshed)
	if refreshed["status"] != "confirmed" || refreshed["confirmations"].(float64) != 32 || refreshed["requiredConfirmations"].(float64) != 12 {
		t.Fatalf("wallet confirmation refresh failed: %v", refreshed)
	}
	status, events := system.request(t, http.MethodGet, "/v1/wallet-broadcasts/"+broadcast["id"].(string)+"/events", nil, system.token, nil)
	requireStatus(t, http.StatusOK, status, events)
	if len(events["items"].([]any)) != 3 {
		t.Fatalf("queued, broadcast, and confirmation observations must be immutable: %v", events)
	}
	status, reconciliation := system.request(t, http.MethodPost, "/v1/wallet-broadcasts/reconcile", map[string]any{}, system.token, nil)
	requireStatus(t, http.StatusOK, status, reconciliation)
	if reconciliation["examined"].(float64) != 0 {
		t.Fatalf("finalized transaction remained in the reconciliation queue: %v", reconciliation)
	}
	var storedPayload string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT signed_payload FROM wallet_broadcasts WHERE id=$1`, broadcast["id"]).Scan(&storedPayload); err != nil {
		t.Fatal(err)
	}
	if storedPayload == "" || storedPayload == "private-key" || storedPayload == "seed-phrase" {
		t.Fatal("unexpected wallet secret material")
	}
}

func TestReconciliationSeverityAndRailFreeze(t *testing.T) {
	system := newTestSystem(t)
	service := reconciliation.NewService(system.db.Pool, true)
	ctx := context.Background()
	expected, err := service.ExpectedFBO(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if expected != 91_248_025 {
		t.Fatalf("USD FBO must exclude multi-asset exchange accounts: got %d", expected)
	}
	cases := []struct {
		variance uint64
		severity string
	}{{99, "sev-3"}, {10_000, "sev-2"}, {100_001, "sev-1"}}
	for index, testCase := range cases {
		run, err := service.Run(ctx, domain.ReconciliationRequest{Provider: fmt.Sprintf("test-provider-%d", index), ObservedMinor: expected + testCase.variance, Cadence: "drill"})
		if err != nil {
			t.Fatal(err)
		}
		if run.Severity != testCase.severity {
			t.Fatalf("variance=%d severity=%s want=%s", testCase.variance, run.Severity, testCase.severity)
		}
		var breakID string
		if err := system.db.Pool.QueryRow(ctx, `SELECT id FROM reconciliation_breaks WHERE run_id=$1`, run.ID).Scan(&breakID); err != nil {
			t.Fatal(err)
		}
		if err := service.ResolveBreak(ctx, breakID, "Verified integration evidence"); err != nil {
			t.Fatal(err)
		}
	}

	run, err := service.Run(ctx, domain.ReconciliationRequest{Provider: "rail-test", Rail: "ach", ObservedMinor: expected + 100_001, Cadence: "drill"})
	if err != nil || run.Severity != "sev-1" {
		t.Fatalf("severe rail break: run=%v err=%v", run, err)
	}
	accountID := openBankAccount(t, system)
	status, frozen := system.request(t, http.MethodPost, "/v1/bank/transfers", transferInput(accountID, "frozen-"+uuid.NewString(), "push", 1000, false), system.token, nil)
	requireStatus(t, http.StatusBadRequest, status, frozen)
	if frozen["error"].(map[string]any)["code"] != "rail_frozen" {
		t.Fatalf("severe break did not freeze ACH: %v", frozen)
	}
}

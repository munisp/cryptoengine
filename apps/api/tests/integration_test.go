package tests

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/banking"
	"github.com/munisp/cryptoengine/apps/api/internal/branch"
	"github.com/munisp/cryptoengine/apps/api/internal/business"
	"github.com/munisp/cryptoengine/apps/api/internal/cards"
	"github.com/munisp/cryptoengine/apps/api/internal/compliance"
	"github.com/munisp/cryptoengine/apps/api/internal/exchange"
	"github.com/munisp/cryptoengine/apps/api/internal/httpapi"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/mojaloop"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/reconciliation"
	"github.com/munisp/cryptoengine/apps/api/internal/risk"
	"github.com/munisp/cryptoengine/apps/api/internal/wallet"
	"github.com/munisp/cryptoengine/apps/api/internal/whatsapp"
)

type testSystem struct {
	db       *platform.Database
	server   *httptest.Server
	token    string
	auth     *platform.AuthService
	ledger   *ledger.Service
	exchange *exchange.Service
}

func newTestSystem(t *testing.T) *testSystem {
	t.Helper()
	riskServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"score":15,"decision":"allow","reasons":["test"],"model_version":"test"}`))
	}))
	t.Cleanup(riskServer.Close)
	cfg := platform.Config{
		DatabaseURL: os.Getenv("TEST_DATABASE_URL"), DataDir: t.TempDir(), Environment: "sandbox",
		AllowDemoAuth: true, JWTSecret: "integration-secret", RiskServiceURL: riskServer.URL,
		WhatsAppVerifyToken: "verify-me", WhatsAppAppSecret: "app-secret", WhatsAppGraphVersion: "v24.0",
		MojaloopCallbackSecret: "mojaloop-test-secret", RampWebhookSecret: "ramp-test-secret",
		CheckoutWebhookSecret: "checkout-test-secret",
	}
	db, err := platform.OpenDatabase(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.SeedSandbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	riskClient := risk.NewClient(cfg.RiskServiceURL)
	ledgerService := ledger.NewService(db.Pool, riskClient)
	auth := platform.NewAuthService(db.Pool, cfg.JWTSecret)
	whatsApp := whatsapp.NewService(db.Pool, ledgerService, cfg)
	exchangeService := exchange.NewService(db.Pool, cfg.Environment)
	if err := exchangeService.SeedSandbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	handler := httpapi.NewServer(cfg, db.Pool, auth, ledgerService, whatsApp)
	handler.SetPlatformServices(httpapi.PlatformServices{
		Banking:        banking.NewService(db.Pool, adapters.NewBank("simulator", "", "")),
		Cards:          cards.NewService(db.Pool, adapters.NewCards("simulator", "", "")),
		Business:       business.NewService(db.Pool, "simulator"),
		Branch:         branch.NewService(db.Pool, adapters.NewBTCPay("", "", "")),
		Compliance:     compliance.NewService(db.Pool, adapters.NewScreening("", "")),
		Wallet:         wallet.NewService(db.Pool, adapters.NewChain("", ""), true),
		Reconciliation: reconciliation.NewService(db.Pool, true),
		Mojaloop:       mojaloop.NewService(db.Pool, adapters.NewMojaloop("", "", true), cfg.MojaloopCallbackSecret),
		Exchange:       exchangeService,
	})
	api := httptest.NewServer(handler.Routes())
	t.Cleanup(api.Close)
	system := &testSystem{db: db, server: api, auth: auth, ledger: ledgerService, exchange: exchangeService}
	_, session := system.request(t, http.MethodPost, "/v1/auth/demo", nil, "", nil)
	system.token = session["token"].(string)
	return system
}

func (s *testSystem) request(t *testing.T, method, path string, body any, bearer string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, s.server.URL+path, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var decoded map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, decoded
}

func TestFinancialVerticalSlice(t *testing.T) {
	system := newTestSystem(t)
	status, before := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	if status != http.StatusOK {
		t.Fatalf("dashboard: %d %v", status, before)
	}
	beforeAccounts := before["accounts"].([]any)
	openingBalance := beforeAccounts[0].(map[string]any)["balanceMinor"].(string)
	status, quote := system.request(t, http.MethodPost, "/v1/quotes", map[string]any{
		"asset": "USDC", "network": "ethereum", "fundingAmountMinor": "10000",
	}, system.token, nil)
	if status != http.StatusCreated || quote["totalFeeMinor"] != "650" {
		t.Fatalf("quote: %d %v", status, quote)
	}
	if quote["provider"] != "sandbox-ramp" || quote["providerMode"] != "simulator" ||
		quote["routingStrategy"] != "best_total_fee" || quote["candidateCount"] != float64(2) || quote["providerQuoteReference"] == "" {
		t.Fatalf("quote routing evidence: %v", quote)
	}
	input := map[string]any{
		"quoteId": quote["id"], "destinationAddress": "0x1111111111111111111111111111111111111111",
		"idempotencyKey": "test-" + uuid.NewString(),
	}
	status, conversion := system.request(t, http.MethodPost, "/v1/conversions", input, system.token, nil)
	if status != http.StatusCreated {
		t.Fatalf("conversion: %d %v", status, conversion)
	}
	if conversion["provider"] != "sandbox-ramp" || conversion["routingStrategy"] != "best_total_fee" || conversion["status"] != "completed" {
		t.Fatalf("conversion routing evidence: %v", conversion)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/conversions", input, system.token, nil)
	if status != http.StatusCreated || replay["id"] != conversion["id"] {
		t.Fatalf("idempotent replay: %d %v", status, replay)
	}
	_, after := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	closingBalance := after["accounts"].([]any)[0].(map[string]any)["balanceMinor"].(string)
	var expected int64
	_, _ = fmt.Sscanf(openingBalance, "%d", &expected)
	expected -= 10_000
	if closingBalance != fmt.Sprintf("%d", expected) {
		t.Fatalf("balance was posted more than once: opening %s closing %s", openingBalance, closingBalance)
	}
	reconciliation := after["reconciliation"].(map[string]any)
	if reconciliation["ledgerBalanced"] != true {
		t.Fatal("ledger is not balanced")
	}
}

func TestWhatsAppWebhookSignatureAndDeduplication(t *testing.T) {
	system := newTestSystem(t)
	_, link := system.request(t, http.MethodPost, "/v1/channels/whatsapp/link-code", map[string]any{}, system.token, nil)
	messageID := "wamid." + uuid.NewString()
	payload := map[string]any{"entry": []any{map[string]any{"changes": []any{map[string]any{"value": map[string]any{
		"messages": []any{map[string]any{"id": messageID, "from": "15550002222", "type": "text", "text": map[string]any{"body": "LINK " + link["code"].(string)}}},
	}}}}}}
	raw, _ := json.Marshal(payload)
	mac := hmac.New(sha256.New, []byte("app-secret"))
	_, _ = mac.Write(raw)
	headers := map[string]string{"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))}
	status, response := system.request(t, http.MethodPost, "/v1/whatsapp/webhook", payload, "", headers)
	if status != http.StatusOK || response["received"] != true {
		t.Fatalf("webhook: %d %v", status, response)
	}
	status, _ = system.request(t, http.MethodPost, "/v1/whatsapp/webhook", payload, "", headers)
	if status != http.StatusOK {
		t.Fatalf("duplicate webhook: %d", status)
	}
	var inbound, outbound int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT
		count(*) FILTER (WHERE direction='inbound'), count(*) FILTER (WHERE direction='outbound')
		FROM channel_messages WHERE provider_message_id=$1 OR external_id='+15550002222'`, messageID).Scan(&inbound, &outbound); err != nil {
		t.Fatal(err)
	}
	if inbound != 1 || outbound != 1 {
		t.Fatalf("duplicate was not suppressed: inbound=%d outbound=%d", inbound, outbound)
	}
	status, balance := system.request(t, http.MethodPost, "/v1/channels/whatsapp/simulate", map[string]any{
		"phoneNumber": "+15550002222", "message": "BALANCE",
	}, system.token, nil)
	if status != http.StatusOK || len(balance["replies"].([]any)) != 1 {
		t.Fatalf("balance command: %d %v", status, balance)
	}
	invalid := map[string]string{"X-Hub-Signature-256": "sha256=0000"}
	status, _ = system.request(t, http.MethodPost, "/v1/whatsapp/webhook", payload, "", invalid)
	if status != http.StatusUnauthorized {
		t.Fatalf("invalid signature accepted: %d", status)
	}
}

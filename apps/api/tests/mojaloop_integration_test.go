package tests

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func mojaloopCallback(t *testing.T, system *testSystem, payload map[string]any, secret string) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	return system.request(t, http.MethodPost, "/v1/providers/mojaloop/webhook", decoded, "", map[string]string{
		"X-Mojaloop-Signature": "sha256=" + hex.EncodeToString(mac.Sum(nil)),
	})
}

func TestMojaloopCommitIsAtomicAndIdempotent(t *testing.T) {
	system := newTestSystem(t)
	_, before := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	opening := before["accounts"].([]any)[0].(map[string]any)["balanceMinor"].(string)
	input := map[string]any{
		"payeeFspId": "dfsp-example", "payeePartyId": "+2348012345678", "amountMinor": "10000",
		"currency": "USD", "idempotencyKey": "mojaloop-" + uuid.NewString(),
	}
	status, transfer := system.request(t, http.MethodPost, "/v1/mojaloop/transfers", input, system.token, nil)
	if status != http.StatusCreated || transfer["state"] != "RESERVED" {
		t.Fatalf("prepare: %d %v", status, transfer)
	}
	status, replay := system.request(t, http.MethodPost, "/v1/mojaloop/transfers", input, system.token, nil)
	if status != http.StatusCreated || replay["id"] != transfer["id"] {
		t.Fatalf("replay: %d %v", status, replay)
	}
	changed := map[string]any{}
	for key, value := range input {
		changed[key] = value
	}
	changed["amountMinor"] = "10001"
	status, conflict := system.request(t, http.MethodPost, "/v1/mojaloop/transfers", changed, system.token, nil)
	if status != http.StatusBadRequest || conflict["error"].(map[string]any)["code"] != "idempotency_conflict" {
		t.Fatalf("changed instruction: %d %v", status, conflict)
	}
	commit := map[string]any{"eventId": "event-" + uuid.NewString(), "transferId": transfer["id"], "transferState": "COMMITTED"}
	status, response := mojaloopCallback(t, system, commit, "wrong-secret")
	if status != http.StatusUnauthorized {
		t.Fatalf("invalid callback signature: %d %v", status, response)
	}
	status, committed := mojaloopCallback(t, system, commit, "mojaloop-test-secret")
	if status != http.StatusOK || committed["state"] != "COMMITTED" {
		t.Fatalf("commit: %d %v", status, committed)
	}
	status, duplicate := mojaloopCallback(t, system, commit, "mojaloop-test-secret")
	if status != http.StatusOK || duplicate["state"] != "COMMITTED" {
		t.Fatalf("duplicate commit: %d %v", status, duplicate)
	}
	_, after := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	closing := after["accounts"].([]any)[0].(map[string]any)["balanceMinor"].(string)
	var expected int64
	_, _ = fmt.Sscanf(opening, "%d", &expected)
	expected -= 10_000
	if closing != fmt.Sprintf("%d", expected) {
		t.Fatalf("commit or replay posted an incorrect balance: opening %s closing %s", opening, closing)
	}
	abort := map[string]any{"eventId": "event-" + uuid.NewString(), "transferId": transfer["id"], "transferState": "ABORTED"}
	status, illegal := mojaloopCallback(t, system, abort, "mojaloop-test-secret")
	if status != http.StatusBadRequest || illegal["error"].(map[string]any)["code"] != "conflict" {
		t.Fatalf("illegal final transition: %d %v", status, illegal)
	}
}

func TestMojaloopAbortReleasesReservation(t *testing.T) {
	system := newTestSystem(t)
	_, before := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	opening := before["accounts"].([]any)[0].(map[string]any)["balanceMinor"].(string)
	status, transfer := system.request(t, http.MethodPost, "/v1/mojaloop/transfers", map[string]any{
		"payeeFspId": "dfsp-example", "payeePartyId": "+2348012345678", "amountMinor": "2500",
		"currency": "USD", "idempotencyKey": "mojaloop-" + uuid.NewString(),
	}, system.token, nil)
	if status != http.StatusCreated {
		t.Fatalf("prepare: %d %v", status, transfer)
	}
	abort := map[string]any{"eventId": "event-" + uuid.NewString(), "transferId": transfer["id"], "transferState": "ABORTED", "errorCode": "PAYEE_REJECTED"}
	status, aborted := mojaloopCallback(t, system, abort, "mojaloop-test-secret")
	if status != http.StatusOK || aborted["state"] != "ABORTED" || aborted["failureCode"] != "PAYEE_REJECTED" {
		t.Fatalf("abort: %d %v", status, aborted)
	}
	_, after := system.request(t, http.MethodGet, "/v1/dashboard", nil, system.token, nil)
	closing := after["accounts"].([]any)[0].(map[string]any)["balanceMinor"].(string)
	if closing != opening {
		t.Fatalf("abort did not release reservation: opening %s closing %s", opening, closing)
	}
	commit := map[string]any{"eventId": "event-" + uuid.NewString(), "transferId": transfer["id"], "transferState": "COMMITTED"}
	status, illegal := mojaloopCallback(t, system, commit, "mojaloop-test-secret")
	if status != http.StatusBadRequest || illegal["error"].(map[string]any)["code"] != "conflict" {
		t.Fatalf("commit after abort: %d %v", status, illegal)
	}
}

package tests

import (
	"context"
	"net/http"
	"testing"

	"github.com/munisp/cryptoengine/apps/api/internal/platform"
)

func TestPasskeyChallengeAndOpaqueSessionBoundary(t *testing.T) {
	system := newTestSystem(t)
	status, body := system.request(t, http.MethodGet, "/v1/auth/passkeys", nil, system.token, nil)
	if status != http.StatusOK || len(body["items"].([]any)) != 0 {
		t.Fatalf("initial passkeys: %d %v", status, body)
	}
	status, begin := system.request(t, http.MethodPost, "/v1/auth/passkeys/register/begin", map[string]any{}, system.token, nil)
	if status != http.StatusOK || begin["challengeId"] == "" || begin["options"] == nil {
		t.Fatalf("begin registration: %d %v", status, begin)
	}
	options := begin["options"].(map[string]any)
	if options["challenge"] == "" || options["rp"] == nil || options["user"] == nil {
		t.Fatalf("incomplete WebAuthn options: %v", options)
	}
	var challengeAlive bool
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT expires_at>now() AND consumed_at IS NULL FROM webauthn_challenges WHERE id=$1`, begin["challengeId"]).Scan(&challengeAlive); err != nil || !challengeAlive {
		t.Fatalf("registration challenge must be persisted unexpired: alive=%v err=%v", challengeAlive, err)
	}
	status, invalid := system.request(t, http.MethodPost, "/v1/auth/passkeys/register/finish", map[string]any{
		"challengeId": begin["challengeId"], "name": "Test device", "credential": map[string]any{"id": "invalid"},
	}, system.token, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid attestation must fail: %d %v", status, invalid)
	}

	var email string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT email FROM users WHERE id='00000000-0000-4000-8000-000000000001'`).Scan(&email); err != nil {
		t.Fatal(err)
	}
	status, unavailable := system.request(t, http.MethodPost, "/v1/auth/passkeys/login/begin", map[string]any{"email": email}, "", nil)
	if status != http.StatusBadRequest {
		t.Fatalf("account without credentials must not begin login: %d %v", status, unavailable)
	}

	auth := platform.NewAuthService(system.db.Pool, "integration-secret")
	session, err := auth.IssuePasskeySession(context.Background(), "00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	status, me := system.request(t, http.MethodGet, "/v1/me", nil, session.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("opaque passkey session: %d %v", status, me)
	}
	status, protected := system.request(t, http.MethodDelete, "/v1/auth/passkeys/00000000-0000-4000-8000-000000000099", nil, session.Token, nil)
	if status != http.StatusNotFound {
		t.Fatalf("passkey session must satisfy step-up middleware: %d %v", status, protected)
	}
	var storedToken string
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT kind FROM auth_sessions WHERE user_id=$1`, session.User.ID).Scan(&storedToken); err != nil || storedToken != "passkey" {
		t.Fatalf("passkey session was not persisted: %v %q", err, storedToken)
	}
}

package tests

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/httpapi"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/risk"
	"github.com/munisp/cryptoengine/apps/api/internal/whatsapp"
)

type oidcFixture struct {
	key       *rsa.PrivateKey
	keyID     atomic.Value
	publicKey atomic.Value
	server    *httptest.Server
}

func newOIDCFixture(t *testing.T) *oidcFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &oidcFixture{key: key}
	fixture.keyID.Store("key-one")
	fixture.publicKey.Store(&key.PublicKey)
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		public := fixture.publicKey.Load().(*rsa.PublicKey)
		document := map[string]any{"keys": []any{map[string]any{
			"kid": fixture.keyID.Load().(string), "kty": "RSA", "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(public.N.Bytes()),
			"e": "AQAB",
		}}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(document)
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *oidcFixture) token(t *testing.T, subject, audience string, roles []string, acr string, expires time.Time) string {
	t.Helper()
	claims := jwt.MapClaims{
		"iss": "https://identity.example.test", "sub": subject, "aud": audience,
		"exp": expires.Unix(), "iat": time.Now().Add(-time.Minute).Unix(),
		"email": subject + "@example.test", "name": "OIDC Integration User",
		"acr": acr, "realm_access": map[string]any{"roles": roles},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = f.keyID.Load().(string)
	signed, err := token.SignedString(f.key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func TestOIDCJWKSRotationProvisioningAndRBAC(t *testing.T) {
	system := newTestSystem(t)
	fixture := newOIDCFixture(t)
	oidc := platform.OIDCConfig{Issuer: "https://identity.example.test", Audience: "anytime-api", JWKSURL: fixture.server.URL}
	auth := platform.NewAuthService(system.db.Pool, "unused", oidc)
	cfg := platform.Config{Environment: "production", OIDCIssuer: oidc.Issuer, OIDCAudience: oidc.Audience, OIDCJWKSURL: oidc.JWKSURL}
	ledgerService := ledger.NewService(system.db.Pool, risk.NewClient("http://127.0.0.1:1"))
	handler := httpapi.NewServer(cfg, system.db.Pool, auth, ledgerService, whatsapp.NewService(system.db.Pool, ledgerService, cfg))
	api := httptest.NewServer(handler.Routes())
	t.Cleanup(api.Close)
	originalURL := system.server.URL
	system.server.URL = api.URL
	t.Cleanup(func() { system.server.URL = originalURL })

	subject := "oidc-" + uuid.NewString()
	token := fixture.token(t, subject, "anytime-api", []string{"customer", "unknown-role"}, "", time.Now().Add(time.Hour))
	status, me := system.request(t, http.MethodGet, "/v1/me", nil, token, nil)
	requireStatus(t, http.StatusOK, status, me)
	if me["kycStatus"] != "pending" || len(me["roles"].([]any)) != 1 || me["roles"].([]any)[0] != "customer" {
		t.Fatalf("OIDC provisioning or role normalization failed: %v", me)
	}
	var accounts int
	if err := system.db.Pool.QueryRow(t.Context(), `SELECT count(*) FROM accounts a JOIN users u ON u.id=a.user_id WHERE u.external_subject=$1 AND a.kind='user_cash'`, subject).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if accounts != 1 {
		t.Fatalf("OIDC customer cash account count=%d", accounts)
	}

	wrongAudience := fixture.token(t, subject, "another-api", []string{"customer"}, "", time.Now().Add(time.Hour))
	status, _ = system.request(t, http.MethodGet, "/v1/me", nil, wrongAudience, nil)
	requireStatus(t, http.StatusUnauthorized, status, map[string]any{})
	expired := fixture.token(t, subject, "anytime-api", []string{"customer"}, "", time.Now().Add(-time.Hour))
	status, _ = system.request(t, http.MethodGet, "/v1/me", nil, expired, nil)
	requireStatus(t, http.StatusUnauthorized, status, map[string]any{})

	customerToken := fixture.token(t, subject, "anytime-api", []string{"customer"}, "aal2", time.Now().Add(time.Hour))
	status, _ = system.request(t, http.MethodGet, "/v1/ops/feature-flags", nil, customerToken, nil)
	requireStatus(t, http.StatusForbidden, status, map[string]any{})

	newKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fixture.key = newKey
	fixture.keyID.Store("key-two")
	fixture.publicKey.Store(&newKey.PublicKey)
	adminToken := fixture.token(t, subject, "anytime-api", []string{"ops_admin"}, "aal2", time.Now().Add(time.Hour))
	status, flags := system.request(t, http.MethodGet, "/v1/ops/feature-flags", nil, adminToken, nil)
	requireStatus(t, http.StatusOK, status, flags)
	status, updated := system.request(t, http.MethodPatch, "/v1/ops/feature-flags/banking.ach", map[string]any{"enabled": true}, adminToken, nil)
	requireStatus(t, http.StatusOK, status, updated)
}

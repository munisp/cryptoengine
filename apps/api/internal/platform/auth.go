package platform

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type OIDCConfig struct {
	Issuer   string
	Audience string
	JWKSURL  string
}

type AuthService struct {
	pool      *pgxpool.Pool
	secret    []byte
	oidc      OIDCConfig
	client    *http.Client
	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	keysUntil time.Time
}

type tokenClaims struct {
	jwt.RegisteredClaims
	Email       string `json:"email"`
	Name        string `json:"name"`
	ACR         string `json:"acr"`
	RealmAccess struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

func NewAuthService(pool *pgxpool.Pool, secret string, oidc ...OIDCConfig) *AuthService {
	config := OIDCConfig{}
	if len(oidc) > 0 {
		config = oidc[0]
	}
	return &AuthService{pool: pool, secret: []byte(secret), oidc: config,
		client: &http.Client{Timeout: 8 * time.Second}, keys: map[string]*rsa.PublicKey{}}
}

func (a *AuthService) IssueDemo(ctx context.Context) (domain.AuthSession, error) {
	user, err := a.UserByID(ctx, "00000000-0000-4000-8000-000000000001")
	if err != nil {
		return domain.AuthSession{}, err
	}
	now := time.Now().UTC()
	claims := tokenClaims{RegisteredClaims: jwt.RegisteredClaims{
		Issuer: "anytime-sandbox", Subject: user.ID,
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(12 * time.Hour)),
	}, Email: user.Email, Name: user.FullName}
	claims.RealmAccess.Roles = user.Roles
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(a.secret)
	return domain.AuthSession{Token: signed, User: user}, err
}

func (a *AuthService) IssuePasskeySession(ctx context.Context, userID string) (domain.AuthSession, error) {
	user, err := a.UserByID(ctx, userID)
	if err != nil {
		return domain.AuthSession{}, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return domain.AuthSession{}, err
	}
	token := "atp_" + base64.RawURLEncoding.EncodeToString(secret)
	hash := sha256.Sum256([]byte(token))
	if _, err := a.pool.Exec(ctx, `INSERT INTO auth_sessions(id,user_id,token_hash,kind,step_up,expires_at)
		VALUES($1,$2,$3,'passkey',true,$4)`, uuid.NewString(), userID, hash[:], time.Now().UTC().Add(12*time.Hour)); err != nil {
		return domain.AuthSession{}, err
	}
	user.StepUp = true
	return domain.AuthSession{Token: token, User: user}, nil
}

func (a *AuthService) userFromPasskeySession(ctx context.Context, token string) (domain.User, error) {
	hash := sha256.Sum256([]byte(token))
	var user domain.User
	var sessionID string
	err := a.pool.QueryRow(ctx, `SELECT s.id,u.id,u.full_name,u.email,u.kyc_status,u.roles FROM auth_sessions s
		JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.kind='passkey' AND s.revoked_at IS NULL AND s.expires_at>now()`, hash[:]).
		Scan(&sessionID, &user.ID, &user.FullName, &user.Email, &user.KYCStatus, &user.Roles)
	if err != nil {
		return domain.User{}, errors.New("invalid or expired passkey session")
	}
	_, _ = a.pool.Exec(ctx, `UPDATE auth_sessions SET last_seen_at=now() WHERE id=$1`, sessionID)
	user.StepUp = true
	return user, nil
}

func (a *AuthService) UserFromAuthorization(ctx context.Context, authorization string) (domain.User, error) {
	if !strings.HasPrefix(authorization, "Bearer ") {
		return domain.User{}, errors.New("missing bearer token")
	}
	claims := &tokenClaims{}
	raw := strings.TrimPrefix(authorization, "Bearer ")
	if strings.HasPrefix(raw, "atp_") {
		return a.userFromPasskeySession(ctx, raw)
	}
	var token *jwt.Token
	var err error
	if a.oidc.JWKSURL != "" {
		token, err = jwt.ParseWithClaims(raw, claims, a.keyForToken,
			jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
			jwt.WithIssuer(a.oidc.Issuer), jwt.WithAudience(a.oidc.Audience), jwt.WithExpirationRequired())
	} else {
		token, err = jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
			if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, errors.New("unexpected signing method")
			}
			return a.secret, nil
		}, jwt.WithIssuer("anytime-sandbox"), jwt.WithExpirationRequired())
	}
	if err != nil || !token.Valid {
		return domain.User{}, errors.New("invalid or expired token")
	}
	var user domain.User
	if a.oidc.JWKSURL != "" {
		user, err = a.userByExternalSubject(ctx, claims.Subject, claims.Email, claims.Name, claims.RealmAccess.Roles)
	} else {
		user, err = a.UserByID(ctx, claims.Subject)
	}
	if err != nil {
		return domain.User{}, errors.New("user is not provisioned")
	}
	user.StepUp = claims.ACR == "aal2" || claims.ACR == "2" || strings.Contains(strings.ToLower(claims.ACR), "multi")
	return user, nil
}

func (a *AuthService) keyForToken(token *jwt.Token) (any, error) {
	kid, _ := token.Header["kid"].(string)
	if kid == "" {
		return nil, errors.New("missing key ID")
	}
	a.mu.RLock()
	key := a.keys[kid]
	fresh := time.Now().Before(a.keysUntil)
	a.mu.RUnlock()
	if key != nil && fresh {
		return key, nil
	}
	if err := a.refreshKeys(context.Background(), key == nil); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if key := a.keys[kid]; key != nil {
		return key, nil
	}
	return nil, errors.New("unknown signing key")
}

func (a *AuthService) refreshKeys(ctx context.Context, force bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !force && time.Now().Before(a.keysUntil) && len(a.keys) > 0 {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.oidc.JWKSURL, nil)
	if err != nil {
		return err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("JWKS endpoint returned %d", resp.StatusCode)
	}
	var document struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&document); err != nil {
		return err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, item := range document.Keys {
		if item.Kty != "RSA" || item.Kid == "" || (item.Use != "" && item.Use != "sig") {
			continue
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(item.N)
		if err != nil {
			continue
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(item.E)
		if err != nil || len(eBytes) > 4 {
			continue
		}
		exponent := 0
		for _, b := range eBytes {
			exponent = exponent<<8 | int(b)
		}
		if exponent < 3 || len(nBytes) < 256 {
			continue
		}
		keys[item.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: exponent}
	}
	if len(keys) == 0 {
		return errors.New("JWKS contains no usable RSA signing keys")
	}
	a.keys = keys
	a.keysUntil = time.Now().Add(15 * time.Minute)
	return nil
}

func (a *AuthService) UserByID(ctx context.Context, id string) (domain.User, error) {
	var user domain.User
	err := a.pool.QueryRow(ctx, `SELECT id, full_name, email, kyc_status, roles FROM users WHERE id=$1`, id).
		Scan(&user.ID, &user.FullName, &user.Email, &user.KYCStatus, &user.Roles)
	return user, err
}

func (a *AuthService) userByExternalSubject(ctx context.Context, subject, email, name string, tokenRoles []string) (domain.User, error) {
	var user domain.User
	err := a.pool.QueryRow(ctx, `SELECT id, full_name, email, kyc_status, roles FROM users WHERE external_subject=$1`, subject).
		Scan(&user.ID, &user.FullName, &user.Email, &user.KYCStatus, &user.Roles)
	if err == nil {
		user.Roles = normalizedRoles(tokenRoles)
		return user, nil
	}
	if subject == "" || !strings.Contains(email, "@") {
		return domain.User{}, errors.New("OIDC subject and email are required")
	}
	if strings.TrimSpace(name) == "" {
		name = strings.Split(email, "@")[0]
	}
	roles := normalizedRoles(tokenRoles)
	id := uuid.NewString()
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO users(id, external_subject, full_name, email, kyc_status, roles)
		VALUES($1,$2,$3,$4,'pending',$5) ON CONFLICT(external_subject) DO NOTHING`, id, subject, strings.TrimSpace(name), strings.ToLower(email), roles); err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO accounts(id, user_id, kind, currency, normal_balance)
		SELECT $1,id,'user_cash','USD','credit' FROM users WHERE external_subject=$2
		ON CONFLICT DO NOTHING`, uuid.NewString(), subject); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	if err := a.pool.QueryRow(ctx, `SELECT id, full_name, email, kyc_status, roles FROM users WHERE external_subject=$1`, subject).
		Scan(&user.ID, &user.FullName, &user.Email, &user.KYCStatus, &user.Roles); err != nil {
		return domain.User{}, err
	}
	user.Roles = roles
	return user, nil
}

func normalizedRoles(input []string) []string {
	allowed := map[string]bool{"customer": true, "ops_admin": true, "compliance_analyst": true, "teller": true, "treasury": true, "sre": true}
	seen := map[string]bool{}
	roles := []string{}
	for _, role := range input {
		if allowed[role] && !seen[role] {
			seen[role] = true
			roles = append(roles, role)
		}
	}
	if len(roles) == 0 {
		roles = []string{"customer"}
	}
	return roles
}

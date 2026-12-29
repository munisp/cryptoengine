package platform

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type PasskeyService struct {
	pool     *pgxpool.Pool
	auth     *AuthService
	webAuthn *webauthn.WebAuthn
}

type PasskeyCredential struct {
	ID           string `json:"id"`
	CredentialID string `json:"credentialId"`
	Name         string `json:"name"`
	CreatedAt    string `json:"createdAt"`
	LastUsedAt   string `json:"lastUsedAt,omitempty"`
}

type passkeyUser struct {
	user        domain.User
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte {
	id, err := uuid.Parse(u.user.ID)
	if err != nil {
		return []byte(u.user.ID)
	}
	return id[:]
}
func (u passkeyUser) WebAuthnName() string        { return u.user.Email }
func (u passkeyUser) WebAuthnDisplayName() string { return u.user.FullName }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential {
	return u.credentials
}

func NewPasskeyService(pool *pgxpool.Pool, auth *AuthService, rpID, displayName string, origins []string) (*PasskeyService, error) {
	engine, err := webauthn.New(&webauthn.Config{
		RPID: rpID, RPDisplayName: displayName, RPOrigins: origins,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
			UserVerification: protocol.VerificationRequired,
		},
	})
	if err != nil {
		return nil, err
	}
	return &PasskeyService{pool: pool, auth: auth, webAuthn: engine}, nil
}

func (s *PasskeyService) user(ctx context.Context, userID string) (passkeyUser, error) {
	user, err := s.auth.UserByID(ctx, userID)
	if err != nil {
		return passkeyUser{}, err
	}
	credentials, err := s.credentials(ctx, userID)
	return passkeyUser{user: user, credentials: credentials}, err
}

func (s *PasskeyService) userByEmail(ctx context.Context, email string) (passkeyUser, error) {
	var id string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM users WHERE email=$1`, strings.ToLower(strings.TrimSpace(email))).Scan(&id); err != nil {
		return passkeyUser{}, errors.New("passkey login is unavailable for this account")
	}
	return s.user(ctx, id)
}

func (s *PasskeyService) credentials(ctx context.Context, userID string) ([]webauthn.Credential, error) {
	rows, err := s.pool.Query(ctx, `SELECT credential FROM passkey_credentials WHERE user_id=$1 ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	credentials := []webauthn.Credential{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var credential webauthn.Credential
		if err := json.Unmarshal(raw, &credential); err != nil {
			return nil, err
		}
		var flags protocol.AuthenticatorFlags
		if credential.Flags.UserPresent {
			flags |= protocol.FlagUserPresent
		}
		if credential.Flags.UserVerified {
			flags |= protocol.FlagUserVerified
		}
		if credential.Flags.BackupEligible {
			flags |= protocol.FlagBackupEligible
		}
		if credential.Flags.BackupState {
			flags |= protocol.FlagBackupState
		}
		credential.Flags = webauthn.NewCredentialFlags(flags)
		credentials = append(credentials, credential)
	}
	return credentials, rows.Err()
}

func (s *PasskeyService) storeChallenge(ctx context.Context, purpose, userID string, session *webauthn.SessionData) (string, error) {
	if session.Expires.IsZero() {
		session.Expires = time.Now().UTC().Add(5 * time.Minute)
	}
	raw, err := json.Marshal(session)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	_, err = s.pool.Exec(ctx, `INSERT INTO webauthn_challenges(id,purpose,user_id,session_data,expires_at)
		VALUES($1,$2,$3,$4,$5)`, id, purpose, userID, raw, session.Expires)
	return id, err
}

func (s *PasskeyService) challenge(ctx context.Context, id, purpose, userID string) (webauthn.SessionData, error) {
	var raw []byte
	if _, err := uuid.Parse(id); err != nil {
		return webauthn.SessionData{}, errors.New("invalid passkey challenge")
	}
	err := s.pool.QueryRow(ctx, `SELECT session_data FROM webauthn_challenges
		WHERE id=$1 AND purpose=$2 AND user_id=$3 AND consumed_at IS NULL AND expires_at>now()`, id, purpose, userID).Scan(&raw)
	if err != nil {
		return webauthn.SessionData{}, errors.New("passkey challenge is invalid or expired")
	}
	var session webauthn.SessionData
	if err := json.Unmarshal(raw, &session); err != nil {
		return webauthn.SessionData{}, err
	}
	return session, nil
}

func (s *PasskeyService) consumeChallenge(ctx context.Context, id string) error {
	result, err := s.pool.Exec(ctx, `UPDATE webauthn_challenges SET consumed_at=now() WHERE id=$1 AND consumed_at IS NULL AND expires_at>now()`, id)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return errors.New("passkey challenge was already used")
	}
	return nil
}

func (s *PasskeyService) BeginRegistration(ctx context.Context, userID string) (string, protocol.PublicKeyCredentialCreationOptions, error) {
	user, err := s.user(ctx, userID)
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	options, session, err := s.webAuthn.BeginRegistration(user,
		webauthn.WithExclusions(webauthn.Credentials(user.credentials).CredentialDescriptors()))
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	id, err := s.storeChallenge(ctx, "registration", userID, session)
	return id, options.Response, err
}

func (s *PasskeyService) FinishRegistration(ctx context.Context, userID, challengeID, name string, response []byte) (PasskeyCredential, error) {
	name = strings.TrimSpace(name)
	if len(name) < 2 || len(name) > 60 {
		return PasskeyCredential{}, errors.New("passkey name must contain 2–60 characters")
	}
	session, err := s.challenge(ctx, challengeID, "registration", userID)
	if err != nil {
		return PasskeyCredential{}, err
	}
	user, err := s.user(ctx, userID)
	if err != nil {
		return PasskeyCredential{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return PasskeyCredential{}, errors.New("invalid passkey registration response")
	}
	credential, err := s.webAuthn.CreateCredential(user, session, parsed)
	if err != nil {
		return PasskeyCredential{}, err
	}
	raw, err := json.Marshal(credential)
	if err != nil {
		return PasskeyCredential{}, err
	}
	id := uuid.NewString()
	if _, err := s.pool.Exec(ctx, `INSERT INTO passkey_credentials(id,user_id,credential_id,name,credential)
		VALUES($1,$2,$3,$4,$5)`, id, userID, credential.ID, name, raw); err != nil {
		return PasskeyCredential{}, err
	}
	if err := s.consumeChallenge(ctx, challengeID); err != nil {
		_, _ = s.pool.Exec(ctx, `DELETE FROM passkey_credentials WHERE id=$1`, id)
		return PasskeyCredential{}, err
	}
	return PasskeyCredential{ID: id, CredentialID: base64.RawURLEncoding.EncodeToString(credential.ID), Name: name, CreatedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

func (s *PasskeyService) BeginLogin(ctx context.Context, email string) (string, string, protocol.PublicKeyCredentialRequestOptions, error) {
	user, err := s.userByEmail(ctx, email)
	if err != nil || len(user.credentials) == 0 {
		return "", "", protocol.PublicKeyCredentialRequestOptions{}, errors.New("passkey login is unavailable for this account")
	}
	options, session, err := s.webAuthn.BeginLogin(user)
	if err != nil {
		return "", "", protocol.PublicKeyCredentialRequestOptions{}, err
	}
	id, err := s.storeChallenge(ctx, "login", user.user.ID, session)
	return id, user.user.ID, options.Response, err
}

func (s *PasskeyService) FinishLogin(ctx context.Context, userID, challengeID string, response []byte) (domain.AuthSession, error) {
	session, err := s.challenge(ctx, challengeID, "login", userID)
	if err != nil {
		return domain.AuthSession{}, err
	}
	user, err := s.user(ctx, userID)
	if err != nil {
		return domain.AuthSession{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return domain.AuthSession{}, errors.New("invalid passkey assertion")
	}
	credential, err := s.webAuthn.ValidateLogin(user, session, parsed)
	if err != nil {
		return domain.AuthSession{}, err
	}
	raw, err := json.Marshal(credential)
	if err != nil {
		return domain.AuthSession{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE passkey_credentials SET credential=$2,last_used_at=now() WHERE user_id=$1 AND credential_id=$3`, userID, raw, credential.ID); err != nil {
		return domain.AuthSession{}, err
	}
	if err := s.consumeChallenge(ctx, challengeID); err != nil {
		return domain.AuthSession{}, err
	}
	return s.auth.IssuePasskeySession(ctx, userID)
}

func (s *PasskeyService) List(ctx context.Context, userID string) ([]PasskeyCredential, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,credential_id,name,created_at,last_used_at FROM passkey_credentials WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []PasskeyCredential{}
	for rows.Next() {
		var item PasskeyCredential
		var credentialID []byte
		var created time.Time
		var lastUsed *time.Time
		if err := rows.Scan(&item.ID, &credentialID, &item.Name, &created, &lastUsed); err != nil {
			return nil, err
		}
		item.CredentialID = base64.RawURLEncoding.EncodeToString(credentialID)
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		if lastUsed != nil {
			item.LastUsedAt = lastUsed.UTC().Format(time.RFC3339)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PasskeyService) Revoke(ctx context.Context, userID, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return errors.New("invalid passkey ID")
	}
	result, err := s.pool.Exec(ctx, `DELETE FROM passkey_credentials WHERE id=$1 AND user_id=$2`, id, userID)
	if err == nil && result.RowsAffected() == 0 {
		return errors.New("passkey not found")
	}
	return err
}

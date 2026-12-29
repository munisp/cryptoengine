package platform

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type AuthService struct {
	pool   *pgxpool.Pool
	secret []byte
}

func NewAuthService(pool *pgxpool.Pool, secret string) *AuthService {
	return &AuthService{pool: pool, secret: []byte(secret)}
}

func (a *AuthService) IssueDemo(ctx context.Context) (domain.AuthSession, error) {
	user, err := a.UserByID(ctx, "00000000-0000-4000-8000-000000000001")
	if err != nil {
		return domain.AuthSession{}, err
	}
	now := time.Now().UTC()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Issuer:    "anytime-sandbox",
		Subject:   user.ID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(12 * time.Hour)),
	})
	signed, err := token.SignedString(a.secret)
	return domain.AuthSession{Token: signed, User: user}, err
}

func (a *AuthService) UserFromAuthorization(ctx context.Context, authorization string) (domain.User, error) {
	if !strings.HasPrefix(authorization, "Bearer ") {
		return domain.User{}, errors.New("missing bearer token")
	}
	claims := &jwt.RegisteredClaims{}
	token, err := jwt.ParseWithClaims(strings.TrimPrefix(authorization, "Bearer "), claims, func(token *jwt.Token) (any, error) {
		if token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, errors.New("unexpected signing method")
		}
		return a.secret, nil
	}, jwt.WithIssuer("anytime-sandbox"), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return domain.User{}, errors.New("invalid or expired token")
	}
	return a.UserByID(ctx, claims.Subject)
}

func (a *AuthService) UserByID(ctx context.Context, id string) (domain.User, error) {
	var user domain.User
	err := a.pool.QueryRow(ctx, `SELECT id, full_name, email, kyc_status FROM users WHERE id=$1`, id).
		Scan(&user.ID, &user.FullName, &user.Email, &user.KYCStatus)
	return user, err
}

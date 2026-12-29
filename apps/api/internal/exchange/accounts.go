package exchange

import (
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

const (
	priceScale    = 100_000_000
	quantityScale = 100_000_000
	costScale     = quantityScale * priceScale / 100 // normalized quantity × price ÷ USD minor
	defaultFeeBPS = 50
	marketMakerID = "00000000-0000-4000-8000-000000000e01"
)

// Exchange quantities use a normalized eight-decimal accounting unit. Native
// chain conversion belongs at the wallet/provider boundary, never in matching.
var decimals = map[string]int{"BTC": 8, "ETH": 8, "SOL": 8, "LTC": 8, "XRP": 8, "TRX": 8, "USDC": 8, "USDT": 8}

func uintString(value uint64) string { return strconv.FormatUint(value, 10) }

func parsePositive(value string) (*big.Int, error) {
	parsed, ok := new(big.Int).SetString(value, 10)
	if !ok || parsed.Sign() <= 0 {
		return nil, fmt.Errorf("invalid positive integer %q", value)
	}
	return parsed, nil
}

func mulDiv(value, multiplier, divisor *big.Int, roundUp bool) *big.Int {
	result := new(big.Int).Mul(value, multiplier)
	if roundUp {
		result.Add(result, new(big.Int).Sub(divisor, big.NewInt(1)))
	}
	return result.Quo(result, divisor)
}

func quoteCost(quantity, price uint64, roundUp bool) (uint64, error) {
	q, p := new(big.Int).SetUint64(quantity), new(big.Int).SetUint64(price)
	result := mulDiv(q, p, new(big.Int).SetUint64(costScale), roundUp)
	if !result.IsUint64() || result.Sign() == 0 {
		return 0, domain.NewError("validation", "Order value is outside the supported exact-integer range")
	}
	return result.Uint64(), nil
}

func feeFor(amount uint64, bps uint64) (uint64, error) {
	result := mulDiv(new(big.Int).SetUint64(amount), new(big.Int).SetUint64(bps), big.NewInt(10_000), true)
	if !result.IsUint64() {
		return 0, domain.NewError("validation", "Fee is outside the supported range")
	}
	return result.Uint64(), nil
}

func safeAdd(values ...uint64) (uint64, error) {
	total := new(big.Int)
	for _, value := range values {
		total.Add(total, new(big.Int).SetUint64(value))
	}
	if !total.IsUint64() {
		return 0, domain.NewError("validation", "Amount exceeds exact integer limits")
	}
	return total.Uint64(), nil
}

func (s *Service) ensureAccountTx(ctx context.Context, tx pgx.Tx, userID, kind, currency, normal string) (string, error) {
	var owner any
	if userID != "" {
		owner = userID
	}
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO accounts(id,user_id,kind,currency,normal_balance) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT((COALESCE(user_id::text,'system')),kind,currency) DO UPDATE SET currency=EXCLUDED.currency RETURNING id`, uuid.NewString(), owner, kind, currency, normal).Scan(&id)
	return id, err
}

func (s *Service) accountTx(ctx context.Context, tx pgx.Tx, userID, kind, currency string) (string, error) {
	normal := "credit"
	if kind == "user_crypto" || kind == "exchange_suspense" && currency != "USD" || kind == "lending_pool" || kind == "yield_rewards_pool" {
		normal = "debit"
	}
	if kind == "lending_pool" || kind == "insurance_fund" {
		normal = "credit"
	}
	return s.ensureAccountTx(ctx, tx, userID, kind, currency, normal)
}

func (s *Service) availableTx(ctx context.Context, tx pgx.Tx, accountID string) (uint64, error) {
	balance, err := ledger.AccountBalanceTx(ctx, tx, accountID)
	if err != nil {
		return 0, domain.NewError("insufficient_funds", "Account has no usable balance")
	}
	return balance, nil
}

func (s *Service) postTx(ctx context.Context, tx pgx.Tx, reference, key, kind string, entries ...ledger.Entry) error {
	_, err := ledger.PostTx(ctx, tx, ledger.PostInput{Reference: reference, IdempotencyKey: key, Kind: kind, Status: "posted", Entries: entries, Metadata: map[string]string{"providerMode": s.mode}})
	return err
}

func (s *Service) reserveTx(ctx context.Context, tx pgx.Tx, userID, asset, reference string, amount uint64) error {
	userKind, sourceKind := "user_cash", "exchange_suspense"
	if asset != "USD" {
		userKind = "user_crypto"
	}
	userAccount, err := s.accountTx(ctx, tx, userID, userKind, asset)
	if err != nil {
		return err
	}
	suspense, err := s.accountTx(ctx, tx, "", sourceKind, asset)
	if err != nil {
		return err
	}
	balance, err := s.availableTx(ctx, tx, userAccount)
	if err != nil {
		return err
	}
	if balance < amount {
		return domain.NewError("insufficient_funds", fmt.Sprintf("Available %s balance is insufficient for reservation", asset))
	}
	fromDirection, toDirection := "debit", "credit"
	if asset != "USD" {
		fromDirection, toDirection = "credit", "debit"
	}
	return s.postTx(ctx, tx, reference+":reserve", "exchange:"+reference+":reserve", "exchange_reservation",
		ledger.Entry{AccountID: userAccount, Direction: fromDirection, AmountMinor: uintString(amount)},
		ledger.Entry{AccountID: suspense, Direction: toDirection, AmountMinor: uintString(amount)})
}

func (s *Service) releaseTx(ctx context.Context, tx pgx.Tx, userID, asset, reference string, amount uint64) error {
	if amount == 0 {
		return nil
	}
	userKind := "user_cash"
	if asset != "USD" {
		userKind = "user_crypto"
	}
	userAccount, err := s.accountTx(ctx, tx, userID, userKind, asset)
	if err != nil {
		return err
	}
	suspense, err := s.accountTx(ctx, tx, "", "exchange_suspense", asset)
	if err != nil {
		return err
	}
	suspenseDirection, userDirection := "debit", "credit"
	if asset != "USD" {
		suspenseDirection, userDirection = "credit", "debit"
	}
	return s.postTx(ctx, tx, reference+":release", "exchange:"+reference+":release", "exchange_release",
		ledger.Entry{AccountID: suspense, Direction: suspenseDirection, AmountMinor: uintString(amount)},
		ledger.Entry{AccountID: userAccount, Direction: userDirection, AmountMinor: uintString(amount)})
}

func marketParts(market string) (string, string, error) {
	parts := strings.Split(market, "-")
	if len(parts) != 2 || parts[1] != "USD" {
		return "", "", domain.NewError("validation", "Market must be a supported asset-USD pair")
	}
	if _, ok := decimals[parts[0]]; !ok {
		return "", "", domain.NewError("validation", "Unsupported base asset")
	}
	return parts[0], parts[1], nil
}

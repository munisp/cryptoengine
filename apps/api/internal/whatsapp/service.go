package whatsapp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
)

type Reply struct {
	Body           string `json:"body"`
	DeliveryStatus string `json:"deliveryStatus"`
}

type Result struct {
	Replies   []Reply `json:"replies"`
	Duplicate bool    `json:"duplicate"`
}

type Service struct {
	pool   *pgxpool.Pool
	ledger *ledger.Service
	cfg    platform.Config
	http   *http.Client
}

func NewService(pool *pgxpool.Pool, ledgerService *ledger.Service, cfg platform.Config) *Service {
	return &Service{pool: pool, ledger: ledgerService, cfg: cfg, http: &http.Client{Timeout: 8 * time.Second}}
}

func (s *Service) CreateLinkCode(ctx context.Context, userID string) (string, string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", "", err
	}
	code := fmt.Sprintf("%06d", value.Int64())
	hash := sha256.Sum256([]byte(code))
	expires := time.Now().UTC().Add(10 * time.Minute)
	_, err = s.pool.Exec(ctx, `INSERT INTO link_codes(id, user_id, channel, code_hash, expires_at)
		VALUES($1,$2,'whatsapp',$3,$4)`, uuid.NewString(), userID, hex.EncodeToString(hash[:]), expires)
	return code, expires.Format(time.RFC3339), err
}

func (s *Service) Handle(ctx context.Context, phone, message, providerMessageID string) (Result, error) {
	if providerMessageID == "" {
		providerMessageID = "sim-" + uuid.NewString()
	}
	command := strings.TrimSpace(message)
	result, err := s.pool.Exec(ctx, `INSERT INTO channel_messages(id, channel, external_id, direction, body, provider_message_id, delivery_status)
		VALUES($1,'whatsapp',$2,'inbound',$3,$4,'received') ON CONFLICT(provider_message_id) DO NOTHING`,
		uuid.NewString(), phone, command, providerMessageID)
	if err != nil {
		return Result{}, err
	}
	if result.RowsAffected() == 0 {
		return Result{Replies: []Reply{}, Duplicate: true}, nil
	}
	var linkedUser string
	_ = s.pool.QueryRow(ctx, `SELECT user_id FROM channel_identities WHERE channel='whatsapp' AND external_id=$1`, phone).Scan(&linkedUser)
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return s.reply(ctx, phone, linkedUser, "Send HELP to see available Anytime commands.")
	}
	switch strings.ToUpper(parts[0]) {
	case "HELP", "HI", "HELLO", "START":
		return s.reply(ctx, phone, linkedUser, "Anytime sandbox commands:\nLINK <code> — link this phone\nBALANCE — cash and wallet balances\nHISTORY — recent activity\nQUOTE 100 USDC ethereum — request a quote\nSTATUS <conversion-id> — conversion status\n\nWhatsApp cannot execute conversions or move funds.")
	case "LINK":
		if len(parts) != 2 {
			return s.reply(ctx, phone, linkedUser, "Usage: LINK <6-digit-code>")
		}
		return s.link(ctx, phone, parts[1])
	case "BALANCE":
		if linkedUser == "" {
			return s.reply(ctx, phone, "", "Link your account first. Create a code in Anytime → WhatsApp, then send LINK <code>.")
		}
		return s.balance(ctx, phone, linkedUser)
	case "HISTORY":
		if linkedUser == "" {
			return s.reply(ctx, phone, "", "Your WhatsApp number is not linked. Send LINK <code> first.")
		}
		return s.history(ctx, phone, linkedUser)
	case "QUOTE":
		if linkedUser == "" {
			return s.reply(ctx, phone, "", "Your WhatsApp number is not linked. Send LINK <code> first.")
		}
		if len(parts) != 4 {
			return s.reply(ctx, phone, linkedUser, "Usage: QUOTE 100 USDC ethereum\nNetworks: ethereum, solana, tron. Assets: USDC, USDT.")
		}
		return s.quote(ctx, phone, linkedUser, parts[1], strings.ToUpper(parts[2]), strings.ToLower(parts[3]))
	case "STATUS":
		if linkedUser == "" || len(parts) != 2 {
			return s.reply(ctx, phone, linkedUser, "Usage: STATUS <conversion-id>")
		}
		return s.status(ctx, phone, linkedUser, parts[1])
	default:
		return s.reply(ctx, phone, linkedUser, "Command not recognized. Send HELP for supported commands.")
	}
}

func (s *Service) link(ctx context.Context, phone, code string) (Result, error) {
	hash := sha256.Sum256([]byte(code))
	var userID, codeID string
	err := s.pool.QueryRow(ctx, `SELECT id, user_id FROM link_codes
		WHERE channel='whatsapp' AND code_hash=$1 AND used_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC LIMIT 1`, hex.EncodeToString(hash[:])).Scan(&codeID, &userID)
	if err != nil {
		return s.reply(ctx, phone, "", "That code is invalid or expired. Generate a fresh code in Anytime.")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `UPDATE link_codes SET used_at=now() WHERE id=$1`, codeID); err != nil {
		return Result{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO channel_identities(id, user_id, channel, external_id)
		VALUES($1,$2,'whatsapp',$3) ON CONFLICT(channel, external_id) DO UPDATE SET user_id=EXCLUDED.user_id`, uuid.NewString(), userID, phone); err != nil {
		return Result{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	return s.reply(ctx, phone, userID, "WhatsApp linked successfully. You can now send BALANCE, HISTORY, or QUOTE 100 USDC ethereum.")
}

func (s *Service) balance(ctx context.Context, phone, userID string) (Result, error) {
	accounts, err := s.ledger.Accounts(ctx, userID)
	if err != nil {
		return Result{}, err
	}
	var lines []string
	for _, account := range accounts {
		if account.Kind == "user_cash" {
			lines = append(lines, "Cash: $"+Money(account.BalanceMinor)+" "+account.Currency)
		}
	}
	wallets, err := s.ledger.Wallets(ctx, userID)
	if err != nil {
		return Result{}, err
	}
	for _, wallet := range wallets {
		lines = append(lines, fmt.Sprintf("%s (%s): %s units [watch-only]", wallet.Asset, wallet.Network, wallet.BalanceAtomic))
	}
	if len(lines) == 0 {
		lines = append(lines, "No balances found.")
	}
	lines = append(lines, "Sandbox balances; not a bank statement.")
	return s.reply(ctx, phone, userID, strings.Join(lines, "\n"))
}

func (s *Service) history(ctx context.Context, phone, userID string) (Result, error) {
	items, err := s.ledger.Activity(ctx, userID, 5)
	if err != nil {
		return Result{}, err
	}
	if len(items) == 0 {
		return s.reply(ctx, phone, userID, "No activity yet.")
	}
	lines := []string{"Recent sandbox activity:"}
	for _, item := range items {
		lines = append(lines, fmt.Sprintf("• %s: %s%s (%s)", item.Description, signedMoney(item.AmountMinor), item.Currency, item.Status))
	}
	return s.reply(ctx, phone, userID, strings.Join(lines, "\n"))
}

func (s *Service) quote(ctx context.Context, phone, userID, amount, asset, network string) (Result, error) {
	minor, err := ParseAmount(amount)
	if err != nil {
		return s.reply(ctx, phone, userID, "Amount must be a positive USD value with at most two decimals, for example QUOTE 100 USDC ethereum.")
	}
	quote, err := s.ledger.CreateQuote(ctx, userID, asset, network, minor)
	if err != nil {
		return s.reply(ctx, phone, userID, "Could not create quote: "+err.Error())
	}
	body := fmt.Sprintf("Sandbox quote %s\nFund: $%s\nVendor fee: $%s\nPlatform fee: $%s\nNetwork fee: $%s\nEstimated payout: %s %s on %s\nExpires: %s\n\nConfirm in the Anytime app. WhatsApp never executes conversions.",
		quote.ID, Money(quote.FundingAmountMinor), Money(quote.VendorFeeMinor), Money(quote.PlatformFeeMinor),
		Money(quote.NetworkFeeMinor), Money(quote.PayoutAmountMinor), quote.Asset, quote.Network, quote.ExpiresAt)
	return s.reply(ctx, phone, userID, body)
}

func (s *Service) status(ctx context.Context, phone, userID, conversionID string) (Result, error) {
	var status, reference string
	err := s.pool.QueryRow(ctx, `SELECT status, settlement_reference FROM conversions WHERE id=$1 AND user_id=$2`, conversionID, userID).Scan(&status, &reference)
	if err != nil {
		return s.reply(ctx, phone, userID, "Conversion not found.")
	}
	return s.reply(ctx, phone, userID, fmt.Sprintf("Conversion %s\nStatus: %s\nSettlement: %s", conversionID, status, reference))
}

func (s *Service) reply(ctx context.Context, phone, userID, body string) (Result, error) {
	status := "recorded"
	providerID := ""
	if s.cfg.WhatsAppLive() {
		var err error
		providerID, err = s.sendCloudMessage(ctx, phone, body)
		if err != nil {
			status = "failed"
		} else {
			status = "sent"
		}
	}
	var owner any
	if userID != "" {
		owner = userID
	}
	var externalMessageID any
	if providerID != "" {
		externalMessageID = providerID
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO channel_messages(id, channel, external_id, user_id, direction, body, provider_message_id, delivery_status)
		VALUES($1,'whatsapp',$2,$3,'outbound',$4,$5,$6)`, uuid.NewString(), phone, owner, body, externalMessageID, status)
	if err != nil {
		return Result{}, err
	}
	return Result{Replies: []Reply{{Body: body, DeliveryStatus: status}}}, nil
}

func (s *Service) sendCloudMessage(ctx context.Context, phone, body string) (string, error) {
	payload, _ := json.Marshal(map[string]any{
		"messaging_product": "whatsapp", "recipient_type": "individual", "to": phone,
		"type": "text", "text": map[string]any{"preview_url": false, "body": body},
	})
	url := fmt.Sprintf("https://graph.facebook.com/%s/%s/messages", s.cfg.WhatsAppGraphVersion, s.cfg.WhatsAppPhoneNumberID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.WhatsAppAccessToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("whatsapp cloud api returned %s", resp.Status)
	}
	var decoded struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(responseBody, &decoded); err == nil && len(decoded.Messages) > 0 {
		return decoded.Messages[0].ID, nil
	}
	return "", nil
}

func (s *Service) ValidSignature(body []byte, signature string) bool {
	if s.cfg.WhatsAppAppSecret == "" {
		return s.cfg.Environment == "sandbox"
	}
	if !strings.HasPrefix(signature, "sha256=") {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.WhatsAppAppSecret))
	_, _ = mac.Write(body)
	expected := mac.Sum(nil)
	provided, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if err != nil || len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare(expected, provided) == 1
}

func ParseAmount(value string) (uint64, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "-") {
		return 0, fmt.Errorf("invalid amount")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || (len(parts) == 2 && len(parts[1]) > 2) {
		return 0, fmt.Errorf("invalid amount")
	}
	whole, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || whole > 10_000_000 {
		return 0, fmt.Errorf("invalid amount")
	}
	fraction := uint64(0)
	if len(parts) == 2 && parts[1] != "" {
		padded := (parts[1] + "00")[:2]
		fraction, err = strconv.ParseUint(padded, 10, 64)
		if err != nil {
			return 0, err
		}
	}
	return whole*100 + fraction, nil
}

func Money(minor string) string {
	value, ok := new(big.Int).SetString(minor, 10)
	if !ok {
		return "0.00"
	}
	sign := ""
	if value.Sign() < 0 {
		sign = "-"
		value.Abs(value)
	}
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(value, big.NewInt(100), remainder)
	return fmt.Sprintf("%s%s.%02d", sign, quotient.String(), remainder.Int64())
}

func signedMoney(minor string) string {
	if strings.HasPrefix(minor, "-") {
		return "-$" + Money(strings.TrimPrefix(minor, "-"))
	}
	return "+$" + Money(minor)
}

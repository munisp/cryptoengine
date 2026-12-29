package adapters

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type BankAccountResult struct {
	ProviderAccountID  string `json:"providerAccountId"`
	AccountNumberLast4 string `json:"accountNumberLast4"`
	RoutingNumber      string `json:"routingNumber"`
	Status             string `json:"status"`
}

type BankPort interface {
	Name() string
	Mode() string
	CreateAccount(context.Context, string) (BankAccountResult, error)
	InitiateTransfer(context.Context, domain.BankTransferRequest, string) (string, error)
}

type SandboxBank struct{}

func (SandboxBank) Name() string { return "sandbox-bank" }
func (SandboxBank) Mode() string { return "simulator" }
func (SandboxBank) CreateAccount(_ context.Context, userID string) (BankAccountResult, error) {
	return BankAccountResult{ProviderAccountID: "sandbox-account-" + userID, AccountNumberLast4: "0421", RoutingNumber: "021000021", Status: "active"}, nil
}
func (SandboxBank) InitiateTransfer(_ context.Context, _ domain.BankTransferRequest, transferID string) (string, error) {
	return "sandbox-bank-transfer-" + transferID, nil
}

type HTTPBank struct {
	Provider string
	HTTP     HTTPClient
}

func (a HTTPBank) Name() string { return a.Provider }
func (a HTTPBank) Mode() string { return "live" }
func (a HTTPBank) CreateAccount(ctx context.Context, userID string) (BankAccountResult, error) {
	var result BankAccountResult
	err := a.HTTP.call(ctx, http.MethodPost, "/v1/accounts", map[string]string{"customerId": userID}, &result, "bank-account:"+userID)
	return result, err
}
func (a HTTPBank) InitiateTransfer(ctx context.Context, input domain.BankTransferRequest, transferID string) (string, error) {
	var result struct {
		ProviderReference string `json:"providerReference"`
	}
	payload := map[string]any{
		"transferId": transferID, "bankAccountId": input.BankAccountID, "rail": input.Rail,
		"direction": input.Direction, "counterpartyName": input.CounterpartyName,
		"counterpartyAccountRef": input.CounterpartyAccountRef,
		"amountMinor":            strconv.FormatUint(input.AmountMinor, 10), "earlyAvailable": input.EarlyAvailable,
	}
	if err := a.HTTP.call(ctx, http.MethodPost, "/v1/transfers", payload, &result, input.IdempotencyKey); err != nil {
		return "", err
	}
	if result.ProviderReference == "" {
		return "", fmt.Errorf("%w: empty transfer reference", ErrProvider)
	}
	return result.ProviderReference, nil
}

func NewBank(provider, baseURL, token string) BankPort {
	if baseURL != "" {
		return HTTPBank{Provider: provider, HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 15 * time.Second}}}
	}
	return SandboxBank{}
}

func SandboxReference(prefix string) string { return prefix + ":" + uuid.NewString() }

func ProviderTimestamp() string { return time.Now().UTC().Format(time.RFC3339) }

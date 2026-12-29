package adapters

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
)

type CheckoutRefundRequest struct {
	RefundID       string `json:"refundId"`
	CheckoutID     string `json:"checkoutId"`
	IdempotencyKey string `json:"idempotencyKey"`
	UserID         string `json:"userId"`
	AmountMinor    uint64 `json:"amountMinor,string"`
	FeeRebateMinor uint64 `json:"feeRebateMinor,string"`
	NetMinor       uint64 `json:"netMinor,string"`
	Reason         string `json:"reason"`
}

type CheckoutRefundExecution struct {
	ProviderReference   string `json:"providerReference"`
	SettlementReference string `json:"settlementReference"`
	Status              string `json:"status"`
}

type CheckoutRefundPort interface {
	Name() string
	Mode() string
	ExecuteRefund(context.Context, CheckoutRefundRequest) (CheckoutRefundExecution, error)
}

type SandboxCheckoutRefund struct{}

func (SandboxCheckoutRefund) Name() string { return "sandbox-checkout" }
func (SandboxCheckoutRefund) Mode() string { return "simulator" }
func (SandboxCheckoutRefund) ExecuteRefund(_ context.Context, input CheckoutRefundRequest) (CheckoutRefundExecution, error) {
	if input.RefundID == "" || input.CheckoutID == "" || input.AmountMinor == 0 {
		return CheckoutRefundExecution{}, fmt.Errorf("invalid sandbox refund")
	}
	return CheckoutRefundExecution{
		ProviderReference: "sandbox-refund-" + uuid.NewString(), SettlementReference: "simulated:" + uuid.NewString(), Status: "completed",
	}, nil
}

type HTTPCheckoutRefund struct {
	Provider string
	HTTP     HTTPClient
}

func NewHTTPCheckoutRefund(provider, baseURL, token string) HTTPCheckoutRefund {
	return HTTPCheckoutRefund{Provider: provider, HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 20 * time.Second}}}
}

func (a HTTPCheckoutRefund) Name() string { return a.Provider }
func (a HTTPCheckoutRefund) Mode() string { return "live" }
func (a HTTPCheckoutRefund) ExecuteRefund(ctx context.Context, input CheckoutRefundRequest) (CheckoutRefundExecution, error) {
	var execution CheckoutRefundExecution
	if err := a.HTTP.call(ctx, http.MethodPost, "/v1/checkout/refunds", input, &execution, input.IdempotencyKey); err != nil {
		return CheckoutRefundExecution{}, err
	}
	execution.Status = "pending"
	execution.SettlementReference = ""
	return execution, nil
}

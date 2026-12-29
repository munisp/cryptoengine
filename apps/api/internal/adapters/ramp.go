package adapters

import (
	"context"
	"fmt"
	"math/bits"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

type RampQuoteRequest struct {
	UserID       string `json:"userId"`
	Asset        string `json:"asset"`
	Network      string `json:"network"`
	FundingMinor uint64 `json:"fundingAmountMinor,string"`
}

type RampQuote struct {
	Provider               string `json:"provider"`
	ProviderMode           string `json:"providerMode"`
	ProviderQuoteReference string `json:"providerQuoteReference"`
	VendorFeeMinor         uint64 `json:"vendorFeeMinor,string"`
	PlatformFeeMinor       uint64 `json:"platformFeeMinor,string"`
	NetworkFeeMinor        uint64 `json:"networkFeeMinor,string"`
	TotalFeeMinor          uint64 `json:"totalFeeMinor,string"`
	PayoutMinor            uint64 `json:"payoutAmountMinor,string"`
}

type RampExecuteRequest struct {
	ConversionID       string    `json:"conversionId"`
	IdempotencyKey     string    `json:"idempotencyKey"`
	UserID             string    `json:"userId"`
	DestinationAddress string    `json:"destinationAddress"`
	Quote              RampQuote `json:"quote"`
	Asset              string    `json:"asset"`
	Network            string    `json:"network"`
}

type RampExecution struct {
	ProviderReference   string `json:"providerReference"`
	SettlementReference string `json:"settlementReference"`
	Status              string `json:"status"`
}

type RampPort interface {
	Name() string
	Mode() string
	Quote(context.Context, RampQuoteRequest) (RampQuote, error)
	Execute(context.Context, RampExecuteRequest) (RampExecution, error)
}

type RampRouter struct {
	providers []RampPort
}

func NewRampRouter(providers ...RampPort) *RampRouter {
	return &RampRouter{providers: providers}
}

func NewSandboxRampRouter() *RampRouter {
	return NewRampRouter(SandboxRamp{provider: "sandbox-ramp", vendorBPS: 100}, SandboxRamp{provider: "sandbox-ramp-plus", vendorBPS: 125})
}

func (r *RampRouter) BestQuote(ctx context.Context, input RampQuoteRequest) (RampQuote, int, error) {
	candidates := make([]RampQuote, 0, len(r.providers))
	for _, provider := range r.providers {
		if provider == nil || strings.TrimSpace(provider.Name()) == "" {
			continue
		}
		quote, err := provider.Quote(ctx, input)
		if err != nil {
			continue
		}
		if !validRampQuote(quote, input.FundingMinor) {
			continue
		}
		quote.Provider = provider.Name()
		quote.ProviderMode = provider.Mode()
		candidates = append(candidates, quote)
	}
	if len(candidates) == 0 {
		return RampQuote{}, 0, fmt.Errorf("no ramp provider returned a valid executable quote")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].TotalFeeMinor == candidates[j].TotalFeeMinor {
			return candidates[i].Provider < candidates[j].Provider
		}
		return candidates[i].TotalFeeMinor < candidates[j].TotalFeeMinor
	})
	return candidates[0], len(candidates), nil
}

func validRampQuote(quote RampQuote, funding uint64) bool {
	if strings.TrimSpace(quote.ProviderQuoteReference) == "" || quote.TotalFeeMinor >= funding {
		return false
	}
	feeSum, carry := bits.Add64(quote.VendorFeeMinor, quote.PlatformFeeMinor, 0)
	if carry != 0 {
		return false
	}
	feeSum, carry = bits.Add64(feeSum, quote.NetworkFeeMinor, 0)
	return carry == 0 && feeSum == quote.TotalFeeMinor && quote.PayoutMinor == funding-quote.TotalFeeMinor
}

func (r *RampRouter) Execute(ctx context.Context, provider string, input RampExecuteRequest) (RampExecution, error) {
	for _, candidate := range r.providers {
		if candidate != nil && candidate.Name() != "" && candidate.Name() == provider {
			return candidate.Execute(ctx, input)
		}
	}
	return RampExecution{}, fmt.Errorf("ramp provider %q is not configured", provider)
}

type SandboxRamp struct {
	provider  string
	vendorBPS uint64
}

func (a SandboxRamp) Name() string { return a.provider }
func (a SandboxRamp) Mode() string { return "simulator" }
func (a SandboxRamp) Quote(_ context.Context, input RampQuoteRequest) (RampQuote, error) {
	networkFees := map[string]uint64{"ethereum": 250, "solana": 5, "tron": 100}
	networkFee, ok := networkFees[input.Network]
	if !ok {
		return RampQuote{}, fmt.Errorf("unsupported ramp network")
	}
	vendorHigh, vendorLow := bits.Mul64(input.FundingMinor, a.vendorBPS)
	platformHigh, platformLow := bits.Mul64(input.FundingMinor, 3)
	if vendorHigh != 0 || platformHigh != 0 {
		return RampQuote{}, fmt.Errorf("ramp fee arithmetic overflow")
	}
	vendor := vendorLow / 10_000
	platform := platformLow / 100
	total, carry := bits.Add64(vendor, platform, 0)
	if carry != 0 {
		return RampQuote{}, fmt.Errorf("ramp fee arithmetic overflow")
	}
	total, carry = bits.Add64(total, networkFee, 0)
	if carry != 0 || total >= input.FundingMinor {
		return RampQuote{}, fmt.Errorf("ramp fees exceed funding")
	}
	return RampQuote{ProviderQuoteReference: a.provider + "-quote-" + uuid.NewString(), VendorFeeMinor: vendor,
		PlatformFeeMinor: platform, NetworkFeeMinor: networkFee, TotalFeeMinor: total, PayoutMinor: input.FundingMinor - total}, nil
}

func (a SandboxRamp) Execute(_ context.Context, input RampExecuteRequest) (RampExecution, error) {
	return RampExecution{ProviderReference: a.provider + "-" + uuid.NewString(), SettlementReference: "simulated:" + uuid.NewString(), Status: "completed"}, nil
}

type HTTPRamp struct {
	Provider string
	HTTP     HTTPClient
}

func NewHTTPRamp(provider, baseURL, token string) HTTPRamp {
	return HTTPRamp{Provider: provider, HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 20 * time.Second}}}
}

func (a HTTPRamp) Name() string { return a.Provider }
func (a HTTPRamp) Mode() string { return "live" }
func (a HTTPRamp) Quote(ctx context.Context, input RampQuoteRequest) (RampQuote, error) {
	var quote RampQuote
	err := a.HTTP.call(ctx, http.MethodPost, "/v1/ramp/quotes", input, &quote, "")
	return quote, err
}
func (a HTTPRamp) Execute(ctx context.Context, input RampExecuteRequest) (RampExecution, error) {
	var execution RampExecution
	err := a.HTTP.call(ctx, http.MethodPost, "/v1/ramp/conversions", input, &execution, input.IdempotencyKey)
	if err != nil {
		return RampExecution{}, err
	}
	// A live provider response starts an execution; only a signed callback can
	// settle it or supply trusted settlement evidence.
	execution.Status = "pending"
	execution.SettlementReference = ""
	return execution, nil
}

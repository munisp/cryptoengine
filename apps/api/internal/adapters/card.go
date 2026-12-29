package adapters

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type CardPort interface {
	Name() string
	Mode() string
	IssueCard(context.Context, string, domain.CardRequest) (string, string, error)
	UpdateControls(context.Context, string, domain.CardControls) error
}

type SandboxCards struct{}

func (SandboxCards) Name() string { return "sandbox-issuer" }
func (SandboxCards) Mode() string { return "simulator" }
func (SandboxCards) IssueCard(_ context.Context, cardID string, input domain.CardRequest) (string, string, error) {
	last4 := "4242"
	if input.Kind == "physical" {
		last4 = "4317"
	}
	return "sandbox-card-" + cardID, last4, nil
}
func (SandboxCards) UpdateControls(context.Context, string, domain.CardControls) error { return nil }

type HTTPCards struct {
	Provider string
	HTTP     HTTPClient
}

func (a HTTPCards) Name() string { return a.Provider }
func (a HTTPCards) Mode() string { return "live" }
func (a HTTPCards) IssueCard(ctx context.Context, cardID string, input domain.CardRequest) (string, string, error) {
	var result struct {
		ProviderReference string `json:"providerReference"`
		Last4             string `json:"last4"`
	}
	err := a.HTTP.call(ctx, http.MethodPost, "/v1/cards", map[string]any{
		"cardId": cardID, "kind": input.Kind, "network": input.Network,
		"spendLimitMinor": input.SpendLimitMinor, "dailyLimitMinor": input.DailyLimitMinor,
	}, &result, "issue-card:"+cardID)
	if err == nil && result.ProviderReference == "" {
		err = fmt.Errorf("%w: empty card reference", ErrProvider)
	}
	return result.ProviderReference, result.Last4, err
}
func (a HTTPCards) UpdateControls(ctx context.Context, providerReference string, controls domain.CardControls) error {
	return a.HTTP.call(ctx, http.MethodPatch, "/v1/cards/"+providerReference+"/controls", controls, nil, "")
}

func NewCards(provider, baseURL, token string) CardPort {
	if baseURL != "" {
		return HTTPCards{Provider: provider, HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 15 * time.Second}}}
	}
	return SandboxCards{}
}

package adapters

import (
	"context"
	"net/http"
	"time"
)

type ScreeningResult struct {
	Status        string `json:"status"`
	ProviderRef   string `json:"providerReference"`
	Matched       bool   `json:"matched"`
	MatchStrength string `json:"matchStrength"`
}

type ScreeningPort interface {
	Mode() string
	Screen(context.Context, string, string) (ScreeningResult, error)
}

type SandboxScreening struct{}

func (SandboxScreening) Mode() string { return "simulator" }
func (SandboxScreening) Screen(_ context.Context, userID, fullName string) (ScreeningResult, error) {
	return ScreeningResult{Status: "clear", ProviderRef: "sandbox-screening-" + userID, Matched: false, MatchStrength: "none"}, nil
}

type HTTPScreening struct{ HTTP HTTPClient }

func (HTTPScreening) Mode() string { return "live" }
func (a HTTPScreening) Screen(ctx context.Context, userID, fullName string) (ScreeningResult, error) {
	var result ScreeningResult
	err := a.HTTP.call(ctx, http.MethodPost, "/v1/screenings", map[string]string{
		"customerId": userID, "fullName": fullName, "lists": "OFAC_SDN,CONSOLIDATED",
	}, &result, "ofac:"+userID)
	return result, err
}

func NewScreening(baseURL, token string) ScreeningPort {
	if baseURL != "" {
		return HTTPScreening{HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 15 * time.Second}}}
	}
	return SandboxScreening{}
}

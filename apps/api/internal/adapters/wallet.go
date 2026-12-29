package adapters

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

type BroadcastResult struct {
	ProviderReference string `json:"providerReference"`
	TransactionHash   string `json:"transactionHash"`
}

type ChainPort interface {
	Mode() string
	Broadcast(context.Context, string, string, string) (BroadcastResult, error)
	Confirmations(context.Context, string, string) (int, error)
}

type SandboxChain struct{}

func (SandboxChain) Mode() string { return "simulator" }
func (SandboxChain) Broadcast(_ context.Context, network, _ string, broadcastID string) (BroadcastResult, error) {
	return BroadcastResult{ProviderReference: "sandbox-node-" + network + "-" + broadcastID, TransactionHash: "simulated:" + broadcastID}, nil
}
func (SandboxChain) Confirmations(context.Context, string, string) (int, error) { return 32, nil }

type HTTPChain struct {
	HTTP HTTPClient
}

func (HTTPChain) Mode() string { return "live" }
func (a HTTPChain) Broadcast(ctx context.Context, network, signedPayload, broadcastID string) (BroadcastResult, error) {
	var result BroadcastResult
	err := a.HTTP.call(ctx, http.MethodPost, "/v1/networks/"+network+"/broadcast", map[string]string{
		"broadcastId": broadcastID, "signedPayload": signedPayload,
	}, &result, "broadcast:"+broadcastID)
	if err == nil && (result.ProviderReference == "" || result.TransactionHash == "") {
		err = fmt.Errorf("%w: incomplete broadcast response", ErrProvider)
	}
	return result, err
}

func (a HTTPChain) Confirmations(ctx context.Context, network, transactionHash string) (int, error) {
	var result struct {
		Confirmations int `json:"confirmations"`
	}
	err := a.HTTP.call(ctx, http.MethodGet, "/v1/networks/"+network+"/transactions/"+transactionHash, nil, &result, "")
	return result.Confirmations, err
}

func NewChain(baseURL, token string) ChainPort {
	if baseURL != "" {
		return HTTPChain{HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 20 * time.Second}}}
	}
	return SandboxChain{}
}

package adapters

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type BroadcastResult struct {
	ProviderReference string `json:"providerReference"`
	TransactionHash   string `json:"transactionHash"`
}

type TransactionStatus struct {
	Status          string `json:"status"`
	Confirmations   int    `json:"confirmations"`
	ReplacementHash string `json:"replacementHash"`
	FailureReason   string `json:"failureReason"`
}

type ChainPort interface {
	Mode() string
	Broadcast(context.Context, string, string, string) (BroadcastResult, error)
	TransactionStatus(context.Context, string, string) (TransactionStatus, error)
}

type SandboxChain struct{}

func (SandboxChain) Mode() string { return "simulator" }
func (SandboxChain) Broadcast(_ context.Context, network, _ string, broadcastID string) (BroadcastResult, error) {
	return BroadcastResult{ProviderReference: "sandbox-node-" + network + "-" + broadcastID, TransactionHash: "simulated:" + broadcastID}, nil
}
func (SandboxChain) TransactionStatus(context.Context, string, string) (TransactionStatus, error) {
	return TransactionStatus{Status: "confirmed", Confirmations: 32}, nil
}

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

func (a HTTPChain) TransactionStatus(ctx context.Context, network, transactionHash string) (TransactionStatus, error) {
	var result TransactionStatus
	err := a.HTTP.call(ctx, http.MethodGet, "/v1/networks/"+network+"/transactions/"+transactionHash, nil, &result, "")
	if err == nil && result.Status == "" {
		if result.Confirmations > 0 {
			result.Status = "broadcast"
		} else {
			err = fmt.Errorf("%w: incomplete transaction status response", ErrProvider)
		}
	}
	return result, err
}

type FailoverChain struct {
	providers []HTTPChain
}

func (FailoverChain) Mode() string { return "live" }

func (f FailoverChain) Broadcast(ctx context.Context, network, signedPayload, broadcastID string) (BroadcastResult, error) {
	failures := make([]error, 0, len(f.providers))
	for _, provider := range f.providers {
		result, err := provider.Broadcast(ctx, network, signedPayload, broadcastID)
		if err == nil {
			return result, nil
		}
		failures = append(failures, err)
	}
	return BroadcastResult{}, errors.Join(failures...)
}

func (f FailoverChain) TransactionStatus(ctx context.Context, network, transactionHash string) (TransactionStatus, error) {
	failures := make([]error, 0, len(f.providers))
	for _, provider := range f.providers {
		result, err := provider.TransactionStatus(ctx, network, transactionHash)
		if err == nil {
			return result, nil
		}
		failures = append(failures, err)
	}
	return TransactionStatus{}, errors.Join(failures...)
}

func NewChain(baseURL, token string) ChainPort {
	var providers []HTTPChain
	for _, endpoint := range strings.Split(baseURL, ",") {
		if endpoint = strings.TrimSpace(endpoint); endpoint != "" {
			providers = append(providers, HTTPChain{HTTP: HTTPClient{BaseURL: endpoint, Token: token, Client: &http.Client{Timeout: 20 * time.Second}}})
		}
	}
	if len(providers) > 1 {
		return FailoverChain{providers: providers}
	}
	if len(providers) == 1 {
		return providers[0]
	}
	return SandboxChain{}
}

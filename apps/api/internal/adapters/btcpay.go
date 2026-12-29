package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type BTCPayPort interface {
	Mode() string
	CreateInvoice(context.Context, string, string, string) (string, error)
}

type SandboxBTCPay struct{}

func (SandboxBTCPay) Mode() string { return "simulator" }
func (SandboxBTCPay) CreateInvoice(_ context.Context, orderID, _, _ string) (string, error) {
	return "sandbox-btcpay-" + orderID, nil
}

type HTTPBTCPay struct {
	BaseURL, StoreID, APIKey string
	Client                   *http.Client
}

func (HTTPBTCPay) Mode() string { return "live" }
func (a HTTPBTCPay) CreateInvoice(ctx context.Context, orderID, amountMinor, asset string) (string, error) {
	minor, err := strconv.ParseUint(amountMinor, 10, 64)
	if err != nil || minor == 0 {
		return "", fmt.Errorf("invalid BTCPay amount")
	}
	amount := fmt.Sprintf("%d.%02d", minor/100, minor%100)
	payload, _ := json.Marshal(map[string]any{
		"amount": amount, "currency": "USD", "metadata": map[string]string{"orderId": orderID, "asset": asset},
		"checkout": map[string]any{"expirationMinutes": 30},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(a.BaseURL, "/")+"/api/v1/stores/"+a.StoreID+"/invoices", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "token "+a.APIKey)
	client := a.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("BTCPay invoice failed with status %d", resp.StatusCode)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", err
	}
	if result.ID == "" {
		return "", fmt.Errorf("BTCPay returned an empty invoice ID")
	}
	return result.ID, nil
}

func NewBTCPay(baseURL, storeID, apiKey string) BTCPayPort {
	if baseURL != "" && storeID != "" && apiKey != "" {
		return HTTPBTCPay{BaseURL: baseURL, StoreID: storeID, APIKey: apiKey, Client: &http.Client{Timeout: 15 * time.Second}}
	}
	return SandboxBTCPay{}
}

package risk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type Client struct {
	baseURL string
	http    *http.Client
}

type request struct {
	UserID                string `json:"user_id"`
	AmountMinor           uint64 `json:"amount_minor"`
	RecentConversionCount int    `json:"recent_conversion_count"`
	DestinationIsNew      bool   `json:"destination_is_new"`
	Channel               string `json:"channel"`
}

func NewClient(baseURL string) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 4 * time.Second}}
}

func (c *Client) Score(ctx context.Context, userID string, amountMinor uint64, recentCount int, destinationIsNew bool, channel string) (domain.RiskDecision, error) {
	payload, err := json.Marshal(request{userID, amountMinor, recentCount, destinationIsNew, channel})
	if err != nil {
		return domain.RiskDecision{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/risk/score", bytes.NewReader(payload))
	if err != nil {
		return domain.RiskDecision{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return domain.RiskDecision{}, fmt.Errorf("risk service unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return domain.RiskDecision{}, fmt.Errorf("risk service returned %s", resp.Status)
	}
	var decision domain.RiskDecision
	if err := json.NewDecoder(resp.Body).Decode(&decision); err != nil {
		return domain.RiskDecision{}, err
	}
	return decision, nil
}

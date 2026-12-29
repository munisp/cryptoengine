package tests

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/wallet"
)

type scriptedChain struct {
	mu        sync.Mutex
	responses []adapters.TransactionStatus
}

func (s *scriptedChain) Mode() string { return "simulator" }
func (s *scriptedChain) Broadcast(_ context.Context, network, _ string, id string) (adapters.BroadcastResult, error) {
	return adapters.BroadcastResult{ProviderReference: "scripted-" + network + "-" + id, TransactionHash: "scripted:" + id}, nil
}
func (s *scriptedChain) TransactionStatus(context.Context, string, string) (adapters.TransactionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.responses) == 0 {
		return adapters.TransactionStatus{Status: "broadcast"}, nil
	}
	result := s.responses[0]
	s.responses = s.responses[1:]
	return result, nil
}

func TestWalletReplacementReorganizationAndImmutableHistory(t *testing.T) {
	system := newTestSystem(t)
	status, created := system.request(t, http.MethodPost, "/v1/wallets", map[string]any{
		"label": "Lifecycle wallet", "asset": "USDC", "network": "ethereum", "address": "0x1111111111111111111111111111111111111111",
	}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, created)
	chain := &scriptedChain{responses: []adapters.TransactionStatus{
		{Status: "confirmed", Confirmations: 12},
		{Status: "reorged", Confirmations: 1},
		{Status: "broadcast", Confirmations: 1},
		{Status: "replaced", ReplacementHash: "replacement-hash"},
		{Status: "confirmed", Confirmations: 12},
	}}
	service := wallet.NewService(system.db.Pool, chain, true)
	ctx := context.Background()
	const userID = "00000000-0000-4000-8000-000000000001"
	item, err := service.Broadcast(ctx, userID, domain.BroadcastRequest{WalletID: created["id"].(string), SignedPayload: "0x0102030405060708",
		NetworkFeeAtomic: 25000, Nonce: 9, ResourceBudget: map[string]any{"computeUnits": 200000}})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"confirmed", "reorged", "broadcast", "replaced", "confirmed"} {
		item, err = service.Refresh(ctx, userID, item.ID)
		if err != nil || item.Status != expected {
			t.Fatalf("lifecycle status=%s want=%s err=%v", item.Status, expected, err)
		}
	}
	if item.TransactionHash != "replacement-hash" || item.NetworkFeeAtomic != "25000" || item.Nonce != "9" || item.Version != 7 {
		t.Fatalf("replacement or execution metadata was lost: %+v", item)
	}
	events, err := service.Events(ctx, userID, item.ID)
	if err != nil || len(events) != 7 {
		t.Fatalf("lifecycle history mismatch: events=%d err=%v", len(events), err)
	}
	if events[2].ToStatus != "confirmed" || events[3].ToStatus != "reorged" || events[5].ToStatus != "replaced" {
		t.Fatalf("immutable transition sequence mismatch: %+v", events)
	}
	chain.responses = append(chain.responses, adapters.TransactionStatus{Status: "broadcast", Confirmations: 1})
	if _, err := service.Refresh(ctx, userID, item.ID); err == nil {
		t.Fatal("confirmed transaction regressed to pending without a reorganization")
	}
	if _, err := system.db.Pool.Exec(ctx, `DELETE FROM wallet_broadcast_events WHERE broadcast_id=$1`, item.ID); err == nil {
		t.Fatal("wallet lifecycle history was mutable")
	}
}

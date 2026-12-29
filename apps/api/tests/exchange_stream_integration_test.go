package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func issueStreamTicket(t *testing.T, system *testSystem, market string) string {
	t.Helper()
	status, response := system.request(t, http.MethodPost, "/v1/exchange/stream-tickets", map[string]any{"market": market}, system.token, nil)
	requireStatus(t, http.StatusCreated, status, response)
	return response["ticket"].(string)
}

func dialMarketStream(system *testSystem, market, ticket string) (*websocket.Conn, *http.Response, error) {
	url := "ws" + strings.TrimPrefix(system.server.URL, "http") + "/v1/exchange/ws?market=" + market + "&ticket=" + ticket
	return websocket.DefaultDialer.Dial(url, nil)
}

func requireHandshakeRejected(t *testing.T, system *testSystem, market, ticket string, status int) {
	t.Helper()
	connection, response, err := dialMarketStream(system, market, ticket)
	if connection != nil {
		connection.Close()
		t.Fatal("rejected stream unexpectedly upgraded")
	}
	if err == nil || response == nil || response.StatusCode != status {
		t.Fatalf("unexpected stream handshake: status=%v err=%v", response, err)
	}
	response.Body.Close()
}

func readStreamSnapshot(t *testing.T, connection *websocket.Conn) domain.MarketStreamSnapshot {
	t.Helper()
	_ = connection.SetReadDeadline(time.Now().Add(10 * time.Second))
	var snapshot domain.MarketStreamSnapshot
	if err := connection.ReadJSON(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestExchangeStreamTicketLifecycleAndSequencedTrade(t *testing.T) {
	system := newTestSystem(t)
	status, _ := system.request(t, http.MethodPost, "/v1/exchange/stream-tickets", map[string]any{"market": "BTC-USD"}, "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ticket issuance returned %d", status)
	}
	requireHandshakeRejected(t, system, "BTC-USD", "not-a-real-ticket", http.StatusUnauthorized)

	expired := issueStreamTicket(t, system, "BTC-USD")
	digest := sha256.Sum256([]byte(expired))
	if _, err := system.db.Pool.Exec(context.Background(), `UPDATE exchange_stream_tickets SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	requireHandshakeRejected(t, system, "BTC-USD", expired, http.StatusUnauthorized)

	ticket := issueStreamTicket(t, system, "BTC-USD")
	var storedHash string
	digest = sha256.Sum256([]byte(ticket))
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT token_hash FROM exchange_stream_tickets WHERE user_id='00000000-0000-4000-8000-000000000001' AND consumed_at IS NULL AND expires_at>now() ORDER BY created_at DESC LIMIT 1`).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash != hex.EncodeToString(digest[:]) || storedHash == ticket {
		t.Fatal("stream ticket was not stored as its SHA-256 hash")
	}
	requireHandshakeRejected(t, system, "ETH-USD", ticket, http.StatusUnauthorized)

	connection, response, err := dialMarketStream(system, "BTC-USD", ticket)
	if err != nil {
		if response != nil {
			response.Body.Close()
		}
		t.Fatal(err)
	}
	initial := readStreamSnapshot(t, connection)
	if initial.Type != "snapshot" || initial.MarketID != "BTC-USD" || initial.Sequence <= 0 || initial.Book.Sequence != initial.Sequence {
		t.Fatalf("invalid initial stream snapshot: %+v", initial)
	}
	if initial.Market.ProviderMode != "simulator" || len(initial.Book.Asks) == 0 || len(initial.Book.Bids) == 0 {
		t.Fatalf("initial snapshot omitted sandbox market state: %+v", initial)
	}

	order := placeMarketBuy(t, system, "1000000")
	update := readStreamSnapshot(t, connection)
	if update.Sequence <= initial.Sequence || update.Book.Sequence != update.Sequence {
		t.Fatalf("stream sequence did not advance: initial=%d update=%d", initial.Sequence, update.Sequence)
	}
	found := false
	for _, trade := range update.Trades {
		if trade.BuyOrderID == order["id"] && trade.Market == "BTC-USD" && trade.ProviderMode == "simulator" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("stream did not include the committed trade: %+v", update.Trades)
	}
	connection.Close()
	requireHandshakeRejected(t, system, "BTC-USD", ticket, http.StatusUnauthorized)
}

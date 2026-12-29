package httpapi

import (
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

func (s *Server) issueExchangeStreamTicket(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Market string `json:"market"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid stream-ticket request")
		return
	}
	ticket, err := s.exchange.IssueStreamTicket(r.Context(), currentUser(r).ID, input.Market)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ticket)
}

func (s *Server) exchangeMarketStream(w http.ResponseWriter, r *http.Request) {
	market := r.URL.Query().Get("market")
	if err := s.exchange.ConsumeStreamTicket(r.Context(), market, r.URL.Query().Get("ticket")); err != nil {
		writeError(w, http.StatusUnauthorized, "stream_ticket_invalid", "Stream ticket is invalid, expired, already used, or for another market")
		return
	}
	upgrader := websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 16 * 1024,
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true
			}
			for _, allowed := range s.cfg.CORSOrigins {
				if origin == allowed {
					return true
				}
			}
			return false
		},
	}
	connection, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer connection.Close()
	connection.SetReadLimit(1024)
	_ = connection.SetReadDeadline(time.Now().Add(60 * time.Second))
	connection.SetPongHandler(func(string) error {
		return connection.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	closed := make(chan error, 1)
	go func() {
		for {
			if _, _, err := connection.ReadMessage(); err != nil {
				closed <- err
				return
			}
		}
	}()
	writeJSONMessage := func(value any) error {
		_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return connection.WriteJSON(value)
	}
	snapshot, err := s.exchange.StreamSnapshot(r.Context(), market)
	if err != nil {
		_ = writeJSONMessage(map[string]any{"type": "error", "code": "snapshot_failed", "message": "Market snapshot is temporarily unavailable"})
		return
	}
	lastSequence := snapshot.Sequence
	if err := writeJSONMessage(snapshot); err != nil {
		return
	}
	poll := time.NewTicker(750 * time.Millisecond)
	ping := time.NewTicker(20 * time.Second)
	defer poll.Stop()
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-closed:
			return
		case <-poll.C:
			sequence, err := s.exchange.MarketSequence(r.Context(), market)
			if err != nil {
				_ = writeJSONMessage(map[string]any{"type": "error", "code": "stream_unavailable", "message": "Market stream is temporarily unavailable"})
				return
			}
			if sequence == lastSequence {
				continue
			}
			snapshot, err = s.exchange.StreamSnapshot(r.Context(), market)
			if err != nil {
				_ = writeJSONMessage(map[string]any{"type": "error", "code": "snapshot_failed", "message": "Market snapshot is temporarily unavailable"})
				return
			}
			if snapshot.Sequence <= lastSequence {
				continue
			}
			lastSequence = snapshot.Sequence
			if err := writeJSONMessage(snapshot); err != nil {
				return
			}
		case <-ping.C:
			_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := connection.WriteControl(websocket.PingMessage, []byte("anytime"), time.Now().Add(5*time.Second)); err != nil {
				return
			}
		}
	}
}

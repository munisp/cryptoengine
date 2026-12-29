package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) mojaloopTransfers(w http.ResponseWriter, r *http.Request) {
	items, err := s.mojaloop.Transfers(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "mojaloop_transfers_failed", "Could not load Mojaloop transfers")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createMojaloopTransfer(w http.ResponseWriter, r *http.Request) {
	var input domain.MojaloopTransferRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid Mojaloop transfer request")
		return
	}
	transfer, err := s.mojaloop.CreateTransfer(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, transfer)
}

func (s *Server) mojaloopCallback(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Callback body is too large")
		return
	}
	if !s.mojaloop.ValidCallback(body, r.Header.Get("X-Mojaloop-Signature")) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Mojaloop callback signature is invalid")
		return
	}
	var input domain.MojaloopCallback
	if err := json.Unmarshal(body, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid Mojaloop callback")
		return
	}
	transfer, err := s.mojaloop.ApplyCallback(r.Context(), input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, transfer)
}

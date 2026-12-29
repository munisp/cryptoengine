package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
)

func (s *Server) rampWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Webhook body is too large")
		return
	}
	if !validWebhook(body, r.Header.Get("X-Anytime-Signature-256"), s.cfg.RampWebhookSecret, s.cfg.Environment == "sandbox") {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Webhook signature is invalid")
		return
	}
	var input ledger.RampProviderEvent
	if err := json.Unmarshal(body, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid ramp webhook")
		return
	}
	item, err := s.ledger.ApplyRampProviderEvent(r.Context(), input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true, "status": item.Status})
}

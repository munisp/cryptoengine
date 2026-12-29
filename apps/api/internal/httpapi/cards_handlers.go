package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) customerCards(w http.ResponseWriter, r *http.Request) {
	items, err := s.cards.List(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cards_failed", "Could not load cards")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) issueCard(w http.ResponseWriter, r *http.Request) {
	var input domain.CardRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid card request")
		return
	}
	item, err := s.cards.Issue(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if item.Kind == "physical" && s.workflows != nil {
		if err := s.workflows.StartCardOrder(r.Context(), item.ID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "workflow_unavailable", "Card order was recorded; retry with the same idempotency key to attach Temporal")
			return
		}
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) updateCardControls(w http.ResponseWriter, r *http.Request) {
	var input domain.CardControls
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid card controls")
		return
	}
	item, err := s.cards.UpdateControls(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) cardAuthorizations(w http.ResponseWriter, r *http.Request) {
	items, err := s.cards.Authorizations(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "authorizations_failed", "Could not load card authorizations")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) authorizeCard(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Environment != "sandbox" {
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
		return
	}
	var input domain.CardAuthorizationRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid authorization request")
		return
	}
	item, err := s.cards.Authorize(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) finalizeCardAuthorization(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Outcome string `json:"outcome"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid authorization outcome")
		return
	}
	if err := s.cards.FinalizeAuthorization(r.Context(), chi.URLParam(r, "id"), input.Outcome); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"completed": true})
}

func (s *Server) cardWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Webhook body is too large")
		return
	}
	if !validWebhook(body, r.Header.Get("X-Anytime-Signature-256"), s.cfg.CardWebhookSecret, s.cfg.Environment == "sandbox") {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Webhook signature is invalid")
		return
	}
	var input struct {
		EventID         string `json:"eventId"`
		EventType       string `json:"eventType"`
		CardID          string `json:"cardId"`
		AuthorizationID string `json:"authorizationId"`
		Outcome         string `json:"outcome"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid card webhook")
		return
	}
	switch input.EventType {
	case "card.activated":
		err = s.cards.ActivateCard(r.Context(), input.CardID, input.EventID)
	case "authorization.finalized":
		err = s.cards.FinalizeAuthorization(r.Context(), input.AuthorizationID, input.Outcome)
	default:
		writeError(w, http.StatusBadRequest, "validation", "Unsupported card event type")
		return
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"received": true})
}

func (s *Server) walletBroadcasts(w http.ResponseWriter, r *http.Request) {
	items, err := s.wallet.List(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "broadcasts_failed", "Could not load signed transaction broadcasts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createWalletBroadcast(w http.ResponseWriter, r *http.Request) {
	var input domain.BroadcastRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid signed transaction broadcast")
		return
	}
	item, err := s.wallet.Broadcast(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) refreshWalletBroadcast(w http.ResponseWriter, r *http.Request) {
	item, err := s.wallet.Refresh(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) reconcileWalletBroadcasts(w http.ResponseWriter, r *http.Request) {
	summary, err := s.wallet.Reconcile(r.Context(), currentUser(r).ID, 100)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) walletBroadcastEvents(w http.ResponseWriter, r *http.Request) {
	items, err := s.wallet.Events(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) retryWalletBroadcast(w http.ResponseWriter, r *http.Request) {
	item, err := s.wallet.Retry(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

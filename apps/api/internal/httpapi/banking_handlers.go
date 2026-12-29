package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) bankAccounts(w http.ResponseWriter, r *http.Request) {
	if s.banking == nil {
		writeError(w, http.StatusServiceUnavailable, "not_configured", "Banking service is not configured")
		return
	}
	items, err := s.banking.Accounts(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "bank_accounts_failed", "Could not load bank accounts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) openBankAccount(w http.ResponseWriter, r *http.Request) {
	item, err := s.banking.OpenAccount(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) bankTransfers(w http.ResponseWriter, r *http.Request) {
	items, err := s.banking.Transfers(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "bank_transfers_failed", "Could not load transfers")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createBankTransfer(w http.ResponseWriter, r *http.Request) {
	var input domain.BankTransferRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid transfer request")
		return
	}
	item, err := s.banking.CreateTransfer(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.workflows != nil {
		if err := s.workflows.StartACH(r.Context(), item.ID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "workflow_unavailable", "Transfer was recorded but Temporal attachment failed; retry with the same idempotency key")
			return
		}
	}
	writeJSON(w, http.StatusCreated, item)
}

type bankResultRequest struct {
	Outcome     string `json:"outcome"`
	FailureCode string `json:"failureCode"`
}

func (s *Server) sandboxBankResult(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Environment != "sandbox" {
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
		return
	}
	var input bankResultRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid sandbox result")
		return
	}
	items, err := s.banking.Transfers(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	for _, transfer := range items {
		if transfer.ID == chi.URLParam(r, "id") {
			if transfer.ProviderMode != "simulator" {
				writeError(w, http.StatusConflict, "not_simulator", "Only simulator transfers can use this route")
				return
			}
			result, err := s.banking.ApplyProviderEvent(r.Context(), "sandbox-"+uuid.NewString(), transfer.ProviderReference, input.Outcome, input.FailureCode)
			if err != nil {
				writeDomainError(w, err)
				return
			}
			if s.workflows != nil {
				_ = s.workflows.SignalACH(r.Context(), result.ID, result.Status)
			}
			writeJSON(w, http.StatusOK, result)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "Transfer not found")
}

func validWebhook(body []byte, signature, secret string, sandbox bool) bool {
	if secret == "" {
		return sandbox
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}

func (s *Server) bankWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Webhook body is too large")
		return
	}
	if !validWebhook(body, r.Header.Get("X-Anytime-Signature-256"), s.cfg.BankWebhookSecret, s.cfg.Environment == "sandbox") {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Webhook signature is invalid")
		return
	}
	var input struct {
		EventID           string `json:"eventId"`
		ProviderReference string `json:"providerReference"`
		Outcome           string `json:"outcome"`
		FailureCode       string `json:"failureCode"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid bank webhook")
		return
	}
	item, err := s.banking.ApplyProviderEvent(r.Context(), input.EventID, input.ProviderReference, input.Outcome, input.FailureCode)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.workflows != nil {
		_ = s.workflows.SignalACH(r.Context(), item.ID, item.Status)
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true, "transferId": item.ID, "status": item.Status})
}

func (s *Server) startScreening(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r).ID
	if s.workflows != nil {
		if err := s.workflows.StartOnboarding(r.Context(), userID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "workflow_unavailable", "Onboarding workflow could not be started")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "in_review"})
		return
	}
	item, err := s.compliance.StartScreening(r.Context(), userID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) privacyExport(w http.ResponseWriter, r *http.Request) {
	encoded, err := s.compliance.ExportUserData(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "export_failed", "Privacy export could not be generated")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=anytime-data-export.json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
}

func normalizeOutcome(value string) string { return strings.ToLower(strings.TrimSpace(value)) }

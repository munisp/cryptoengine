package httpapi

import (
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) refunds(w http.ResponseWriter, r *http.Request) {
	items, err := s.business.Refunds(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "refunds_failed", "Could not load merchant refunds")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createRefund(w http.ResponseWriter, r *http.Request) {
	var input domain.RefundRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid merchant refund request")
		return
	}
	item, err := s.business.CreateRefund(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) cardDisputes(w http.ResponseWriter, r *http.Request) {
	items, err := s.cards.Disputes(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "disputes_failed", "Could not load card disputes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createCardDispute(w http.ResponseWriter, r *http.Request) {
	var input domain.DisputeRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid card dispute request")
		return
	}
	item, err := s.cards.CreateDispute(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) resolveCardDispute(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Outcome string `json:"outcome"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid dispute outcome")
		return
	}
	item, err := s.cards.ResolveDispute(r.Context(), chi.URLParam(r, "id"), input.Outcome)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) payouts(w http.ResponseWriter, r *http.Request) {
	items, err := s.banking.Payouts(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "payouts_failed", "Could not load payouts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createPayout(w http.ResponseWriter, r *http.Request) {
	var input domain.PayoutRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid payout request")
		return
	}
	item, err := s.banking.CreatePayout(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.workflows != nil {
		if err := s.workflows.StartACH(r.Context(), item.ID); err != nil {
			writeError(w, http.StatusServiceUnavailable, "workflow_unavailable", "Payout was recorded but Temporal attachment failed; retry with the same idempotency key")
			return
		}
	}
	writeJSON(w, http.StatusCreated, item)
}

type exportResponseWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *exportResponseWriter) Write(payload []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(payload)
}

func (s *Server) accountingExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="anytime-accounting.csv"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writer := &exportResponseWriter{ResponseWriter: w}
	if err := s.business.ExportAccounting(r.Context(), currentUser(r).ID, r.URL.Query().Get("from"), r.URL.Query().Get("to"), writer); err != nil {
		if !writer.wrote {
			writeDomainError(w, err)
			return
		}
		log.Printf("accounting export interrupted: %v", err)
	}
}

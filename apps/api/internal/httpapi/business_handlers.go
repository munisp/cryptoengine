package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/business"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) invoices(w http.ResponseWriter, r *http.Request) {
	items, err := s.business.Invoices(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "invoices_failed", "Could not load invoices")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createInvoice(w http.ResponseWriter, r *http.Request) {
	var input domain.InvoiceRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid invoice request")
		return
	}
	item, err := s.business.CreateInvoice(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) payInvoice(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Environment != "sandbox" {
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
		return
	}
	item, err := s.business.MarkInvoicePaid(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) publicInvoice(w http.ResponseWriter, r *http.Request) {
	item, err := s.business.PublicInvoice(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) createExpense(w http.ResponseWriter, r *http.Request) {
	var input domain.ExpenseRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid expense")
		return
	}
	item, err := s.business.CreateExpense(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) expenseReport(w http.ResponseWriter, r *http.Request) {
	report, err := s.business.ExpenseReport(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "expenses_failed", "Could not build expense report")
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) checkouts(w http.ResponseWriter, r *http.Request) {
	items, err := s.business.Checkouts(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "checkouts_failed", "Could not load merchant checkouts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createCheckout(w http.ResponseWriter, r *http.Request) {
	var input domain.CheckoutRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid merchant checkout")
		return
	}
	item, err := s.business.CreateCheckout(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) settleCheckout(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Environment != "sandbox" {
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
		return
	}
	item, err := s.business.SettleCheckout(r.Context(), chi.URLParam(r, "id"), "sandbox-"+uuid.NewString())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) checkoutWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Webhook body is too large")
		return
	}
	if !validWebhook(body, r.Header.Get("X-Anytime-Signature-256"), s.cfg.CheckoutWebhookSecret, s.cfg.Environment == "sandbox") {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Webhook signature is invalid")
		return
	}
	var input struct {
		EventID             string `json:"eventId"`
		EventType           string `json:"eventType"`
		CheckoutID          string `json:"checkoutId"`
		RefundID            string `json:"refundId"`
		ProviderReference   string `json:"providerReference"`
		Outcome             string `json:"outcome"`
		SettlementReference string `json:"settlementReference"`
		FailureCode         string `json:"failureCode"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid checkout webhook")
		return
	}
	status := ""
	switch input.EventType {
	case "", "checkout.settled":
		item, settleErr := s.business.SettleCheckout(r.Context(), input.CheckoutID, input.EventID)
		err = settleErr
		status = item.Status
	case "checkout.refund", "refund.completed", "refund.failed":
		if input.EventType == "refund.completed" {
			input.Outcome = "completed"
		} else if input.EventType == "refund.failed" {
			input.Outcome = "failed"
		}
		item, refundErr := s.business.ApplyRefundProviderEvent(r.Context(), business.RefundProviderEvent{
			EventID: input.EventID, RefundID: input.RefundID, ProviderReference: input.ProviderReference,
			Outcome: input.Outcome, SettlementReference: input.SettlementReference, FailureCode: input.FailureCode,
		})
		err = refundErr
		status = item.Status
	default:
		writeError(w, http.StatusBadRequest, "validation", "Unsupported checkout event type")
		return
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true, "status": status})
}

func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT id, kind, title, body, COALESCE(to_char(read_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),''), created_at FROM notifications WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "notifications_failed", "Could not load notifications")
		return
	}
	defer rows.Close()
	items := []domain.Notification{}
	for rows.Next() {
		var item domain.Notification
		var created time.Time
		if err := rows.Scan(&item.ID, &item.Kind, &item.Title, &item.Body, &item.ReadAt, &created); err != nil {
			writeError(w, http.StatusInternalServerError, "notifications_failed", "Could not read notifications")
			return
		}
		item.CreatedAt = created.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) readNotification(w http.ResponseWriter, r *http.Request) {
	_, err := s.pool.Exec(r.Context(), `UPDATE notifications SET read_at=now() WHERE id=$1 AND user_id=$2`, chi.URLParam(r, "id"), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "notification_failed", "Could not update notification")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"read": true})
}

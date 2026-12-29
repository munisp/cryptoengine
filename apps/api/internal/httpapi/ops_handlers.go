package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/workflows"
)

func (s *Server) branches(w http.ResponseWriter, r *http.Request) {
	items, err := s.branch.Branches(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "branches_failed", "Could not load branches")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) branchOrders(w http.ResponseWriter, r *http.Request) {
	items, err := s.branch.Orders(r.Context(), r.URL.Query().Get("branchId"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "branch_orders_failed", "Could not load branch orders")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createBranchOrder(w http.ResponseWriter, r *http.Request) {
	var input domain.OTCRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid OTC order")
		return
	}
	item, err := s.branch.CreateOrder(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) complianceCases(w http.ResponseWriter, r *http.Request) {
	items, err := s.compliance.List(r.Context(), r.URL.Query().Get("status"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "compliance_cases_failed", "Could not load compliance cases")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createComplianceCase(w http.ResponseWriter, r *http.Request) {
	var input domain.CaseRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid compliance case")
		return
	}
	item, err := s.compliance.CreateCase(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) reviewComplianceCase(w http.ResponseWriter, r *http.Request) {
	var input domain.CaseReviewRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid case review")
		return
	}
	item, err := s.compliance.Review(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.workflows != nil && item.Kind == "kyc" && item.UserID != "" {
		_ = s.workflows.SignalKYC(r.Context(), item.UserID, input)
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) reconciliationRuns(w http.ResponseWriter, r *http.Request) {
	items, err := s.reconciliation.Runs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reconciliation_failed", "Could not load reconciliation runs")
		return
	}
	expected, err := s.reconciliation.ExpectedFBO(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reconciliation_failed", "Could not calculate expected FBO balance")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "expectedMinor": strconv.FormatUint(expected, 10)})
}

func (s *Server) reconciliationBreaks(w http.ResponseWriter, r *http.Request) {
	items, err := s.reconciliation.Breaks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "reconciliation_failed", "Could not load reconciliation breaks")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) runReconciliation(w http.ResponseWriter, r *http.Request) {
	var input domain.ReconciliationRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid reconciliation request")
		return
	}
	var item domain.ReconciliationRun
	var err error
	if s.workflows != nil {
		item, err = s.workflows.ExecuteReconciliation(r.Context(), workflows.ReconciliationInput{Request: input})
	} else {
		item, err = s.reconciliation.Run(r.Context(), input)
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) resolveReconciliationBreak(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid break resolution")
		return
	}
	if err := s.reconciliation.ResolveBreak(r.Context(), chi.URLParam(r, "id"), input.Reason); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"resolved": true})
}

func (s *Server) auditRecords(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT id, COALESCE(actor_id::text,''), actor_subject, action,
		resource_type, resource_id, request_id, step_up, COALESCE(ip_address::text,''), detail, created_at
		FROM audit_log ORDER BY id DESC LIMIT 200`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "audit_failed", "Could not load audit records")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var id int64
		var actorID, subject, action, resourceType, resourceID, requestID, ip string
		var stepUp bool
		var detail []byte
		var created time.Time
		if err := rows.Scan(&id, &actorID, &subject, &action, &resourceType, &resourceID, &requestID, &stepUp, &ip, &detail, &created); err != nil {
			writeError(w, http.StatusInternalServerError, "audit_failed", "Could not read audit records")
			return
		}
		var parsed any
		_ = json.Unmarshal(detail, &parsed)
		items = append(items, map[string]any{"id": id, "actorId": actorID, "actorSubject": subject,
			"action": action, "resourceType": resourceType, "resourceId": resourceID,
			"requestId": requestID, "stepUp": stepUp, "ipAddress": ip, "detail": parsed,
			"createdAt": created.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) featureFlags(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT key, enabled, rules, updated_at FROM feature_flags ORDER BY key`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "feature_flags_failed", "Could not load feature flags")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var key string
		var enabled bool
		var rules []byte
		var updated time.Time
		if err := rows.Scan(&key, &enabled, &rules, &updated); err != nil {
			writeError(w, http.StatusInternalServerError, "feature_flags_failed", "Could not read feature flags")
			return
		}
		var parsed any
		_ = json.Unmarshal(rules, &parsed)
		items = append(items, map[string]any{"key": key, "enabled": enabled, "rules": parsed, "updatedAt": updated.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) updateFeatureFlag(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid feature flag")
		return
	}
	command, err := s.pool.Exec(r.Context(), `UPDATE feature_flags SET enabled=$2, updated_at=now() WHERE key=$1`, chi.URLParam(r, "key"), input.Enabled)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "feature_flag_failed", "Could not update feature flag")
		return
	}
	if command.RowsAffected() != 1 {
		writeError(w, http.StatusNotFound, "not_found", "Feature flag not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"updated": true})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	var migrations int
	if err := s.pool.QueryRow(r.Context(), `SELECT count(*) FROM schema_migrations`).Scan(&migrations); err != nil || migrations < 4 {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "Database migrations are not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "migrations": migrations, "temporalConfigured": s.workflows != nil})
}

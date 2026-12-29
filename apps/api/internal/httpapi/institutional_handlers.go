package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) portfolioMargin(w http.ResponseWriter, r *http.Request) {
	item, err := s.exchange.PortfolioMargin(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) configurePortfolioMargin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid portfolio-margin configuration")
		return
	}
	item, err := s.exchange.ConfigurePortfolioMargin(r.Context(), currentUser(r).ID, input.Enabled)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) optionPositions(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.Options(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) openOption(w http.ResponseWriter, r *http.Request) {
	var input domain.OptionRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid option request")
		return
	}
	item, err := s.exchange.OpenOption(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) institutionalRFQs(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.RFQs(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createInstitutionalRFQ(w http.ResponseWriter, r *http.Request) {
	var input domain.RFQRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid RFQ request")
		return
	}
	item, err := s.exchange.CreateRFQ(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) acceptInstitutionalRFQ(w http.ResponseWriter, r *http.Request) {
	item, err := s.exchange.AcceptRFQ(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

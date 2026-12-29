package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

func (s *Server) exchangeMarkets(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.Markets(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) exchangeOrderBook(w http.ResponseWriter, r *http.Request) {
	book, err := s.exchange.OrderBook(r.Context(), chi.URLParam(r, "market"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, book)
}

func (s *Server) exchangeDirectSnapshot(w http.ResponseWriter, r *http.Request) {
	snapshot, err := s.exchange.StreamSnapshot(r.Context(), chi.URLParam(r, "market"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) exchangeOrders(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.Orders(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) placeExchangeOrder(w http.ResponseWriter, r *http.Request) {
	var input domain.OrderRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid order request")
		return
	}
	item, err := s.exchange.PlaceOrder(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) cancelExchangeOrder(w http.ResponseWriter, r *http.Request) {
	item, err := s.exchange.CancelOrder(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) exchangeTrades(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.Trades(r.Context(), currentUser(r).ID, r.URL.Query().Get("market"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createRecurringBuy(w http.ResponseWriter, r *http.Request) {
	var input domain.RecurringBuyRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid recurring buy")
		return
	}
	item, err := s.exchange.CreateRecurringBuy(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) recurringBuys(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.RecurringBuys(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) updateRecurringBuy(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid recurring-buy action")
		return
	}
	if err := s.exchange.UpdateRecurringBuy(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), input.Action); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"updated": true})
}

func (s *Server) openDerivative(w http.ResponseWriter, r *http.Request) {
	var input domain.DerivativeRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid derivative request")
		return
	}
	item, err := s.exchange.OpenDerivative(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) derivativePositions(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.Derivatives(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) closeDerivative(w http.ResponseWriter, r *http.Request) {
	item, err := s.exchange.CloseDerivative(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), false)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) openLoan(w http.ResponseWriter, r *http.Request) {
	var input domain.LoanRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid loan request")
		return
	}
	item, err := s.exchange.OpenLoan(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) marginLoans(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.Loans(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) repayLoan(w http.ResponseWriter, r *http.Request) {
	item, err := s.exchange.RepayLoan(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) stakeYield(w http.ResponseWriter, r *http.Request) {
	var input domain.YieldRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid staking request")
		return
	}
	item, err := s.exchange.Stake(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) yieldPositions(w http.ResponseWriter, r *http.Request) {
	items, err := s.exchange.YieldPositions(r.Context(), currentUser(r).ID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) unstakeYield(w http.ResponseWriter, r *http.Request) {
	item, err := s.exchange.Unstake(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) runRiskMarking(w http.ResponseWriter, r *http.Request) {
	if err := s.exchange.MarkRisk(r.Context()); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"completed": true})
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/munisp/cryptoengine/apps/api/internal/banking"
	"github.com/munisp/cryptoengine/apps/api/internal/branch"
	"github.com/munisp/cryptoengine/apps/api/internal/business"
	"github.com/munisp/cryptoengine/apps/api/internal/cards"
	"github.com/munisp/cryptoengine/apps/api/internal/compliance"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/exchange"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/mojaloop"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/reconciliation"
	"github.com/munisp/cryptoengine/apps/api/internal/wallet"
	"github.com/munisp/cryptoengine/apps/api/internal/whatsapp"
	"github.com/munisp/cryptoengine/apps/api/internal/workflows"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Server struct {
	cfg            platform.Config
	pool           *pgxpool.Pool
	auth           *platform.AuthService
	passkeys       *platform.PasskeyService
	ledger         *ledger.Service
	whatsapp       *whatsapp.Service
	banking        *banking.Service
	cards          *cards.Service
	business       *business.Service
	branch         *branch.Service
	compliance     *compliance.Service
	wallet         *wallet.Service
	reconciliation *reconciliation.Service
	mojaloop       *mojaloop.Service
	exchange       *exchange.Service
	workflows      *workflows.Client
}

type PlatformServices struct {
	Banking        *banking.Service
	Cards          *cards.Service
	Business       *business.Service
	Branch         *branch.Service
	Compliance     *compliance.Service
	Wallet         *wallet.Service
	Reconciliation *reconciliation.Service
	Mojaloop       *mojaloop.Service
	Exchange       *exchange.Service
	Workflows      *workflows.Client
}

func NewServer(cfg platform.Config, pool *pgxpool.Pool, auth *platform.AuthService, ledgerService *ledger.Service, whatsAppService *whatsapp.Service) *Server {
	if cfg.WebAuthnRPID == "" {
		cfg.WebAuthnRPID = "localhost"
	}
	if cfg.WebAuthnRPDisplayName == "" {
		cfg.WebAuthnRPDisplayName = "Anytime"
	}
	if len(cfg.CORSOrigins) == 0 {
		cfg.CORSOrigins = []string{"http://localhost:3000"}
	}
	passkeys, err := platform.NewPasskeyService(pool, auth, cfg.WebAuthnRPID, cfg.WebAuthnRPDisplayName, cfg.CORSOrigins)
	if err != nil {
		panic("invalid WebAuthn configuration: " + err.Error())
	}
	return &Server{cfg: cfg, pool: pool, auth: auth, passkeys: passkeys, ledger: ledgerService, whatsapp: whatsAppService}
}

func (s *Server) SetPlatformServices(services PlatformServices) {
	s.banking = services.Banking
	s.cards = services.Cards
	s.business = services.Business
	s.branch = services.Branch
	s.compliance = services.Compliance
	s.wallet = services.Wallet
	s.reconciliation = services.Reconciliation
	s.mojaloop = services.Mojaloop
	s.exchange = services.Exchange
	s.workflows = services.Workflows
}

func (s *Server) Routes() http.Handler {
	router := chi.NewRouter()
	router.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer)
	router.Use(s.securityHeaders, s.cors, s.rateLimit, s.measureRequests)
	router.Get("/health", s.health)
	router.Get("/ready", s.ready)
	router.Method(http.MethodGet, "/metrics", promhttp.Handler())
	router.Post("/v1/auth/demo", s.demoAuth)
	router.Post("/v1/auth/passkeys/login/begin", s.beginPasskeyLogin)
	router.Post("/v1/auth/passkeys/login/finish", s.finishPasskeyLogin)
	router.Get("/v1/whatsapp/webhook", s.verifyWhatsApp)
	router.Post("/v1/whatsapp/webhook", s.receiveWhatsApp)
	router.Post("/v1/providers/bank/webhook", s.bankWebhook)
	router.Post("/v1/providers/cards/webhook", s.cardWebhook)
	router.Post("/v1/providers/checkout/webhook", s.checkoutWebhook)
	router.Post("/v1/providers/ramp/webhook", s.rampWebhook)
	router.Post("/v1/providers/mojaloop/webhook", s.mojaloopCallback)
	router.Get("/v1/public/invoices/{token}", s.publicInvoice)
	router.Get("/v1/exchange/ws", s.exchangeMarketStream)
	router.Get("/v1/exchange/direct/{market}/snapshot", s.exchangeDirectSnapshot)
	router.Group(func(private chi.Router) {
		private.Use(s.requireAuth)
		private.Use(s.auditMutations)
		private.Get("/v1/me", s.me)
		private.Get("/v1/auth/passkeys", s.passkeyCredentials)
		private.Post("/v1/auth/passkeys/register/begin", s.beginPasskeyRegistration)
		private.Post("/v1/auth/passkeys/register/finish", s.finishPasskeyRegistration)
		private.With(s.requireStepUp).Delete("/v1/auth/passkeys/{id}", s.revokePasskey)
		private.Get("/v1/dashboard", s.dashboard)
		private.Get("/v1/activity", s.activity)
		private.Post("/v1/quotes", s.createQuote)
		private.Post("/v1/conversions", s.createConversion)
		private.Get("/v1/exchange/markets", s.exchangeMarkets)
		private.Get("/v1/exchange/markets/{market}/book", s.exchangeOrderBook)
		private.Post("/v1/exchange/stream-tickets", s.issueExchangeStreamTicket)
		private.Get("/v1/exchange/orders", s.exchangeOrders)
		private.Post("/v1/exchange/orders", s.placeExchangeOrder)
		private.Post("/v1/exchange/orders/{id}/cancel", s.cancelExchangeOrder)
		private.Get("/v1/exchange/trades", s.exchangeTrades)
		private.Get("/v1/exchange/recurring", s.recurringBuys)
		private.Post("/v1/exchange/recurring", s.createRecurringBuy)
		private.Patch("/v1/exchange/recurring/{id}", s.updateRecurringBuy)
		private.Get("/v1/derivatives/positions", s.derivativePositions)
		private.With(s.requireStepUp).Post("/v1/derivatives/positions", s.openDerivative)
		private.With(s.requireStepUp).Post("/v1/derivatives/positions/{id}/close", s.closeDerivative)
		private.Get("/v1/portfolio-margin", s.portfolioMargin)
		private.With(s.requireStepUp).Put("/v1/portfolio-margin", s.configurePortfolioMargin)
		private.Get("/v1/options/positions", s.optionPositions)
		private.With(s.requireStepUp).Post("/v1/options/positions", s.openOption)
		private.Get("/v1/exchange/rfqs", s.institutionalRFQs)
		private.With(s.requireStepUp).Post("/v1/exchange/rfqs", s.createInstitutionalRFQ)
		private.With(s.requireStepUp).Post("/v1/exchange/rfqs/{id}/accept", s.acceptInstitutionalRFQ)
		private.Get("/v1/lending/loans", s.marginLoans)
		private.With(s.requireStepUp).Post("/v1/lending/loans", s.openLoan)
		private.With(s.requireStepUp).Post("/v1/lending/loans/{id}/repay", s.repayLoan)
		private.Get("/v1/yield/positions", s.yieldPositions)
		private.With(s.requireStepUp).Post("/v1/yield/positions", s.stakeYield)
		private.With(s.requireStepUp).Post("/v1/yield/positions/{id}/unstake", s.unstakeYield)
		private.Get("/v1/wallets", s.wallets)
		private.Post("/v1/wallets", s.createWallet)
		private.Get("/v1/wallet-broadcasts", s.walletBroadcasts)
		private.Post("/v1/wallet-broadcasts", s.createWalletBroadcast)
		private.Post("/v1/wallet-broadcasts/reconcile", s.reconcileWalletBroadcasts)
		private.Get("/v1/wallet-broadcasts/{id}/events", s.walletBroadcastEvents)
		private.Post("/v1/wallet-broadcasts/{id}/refresh", s.refreshWalletBroadcast)
		private.Post("/v1/wallet-broadcasts/{id}/retry", s.retryWalletBroadcast)
		private.Get("/v1/bank/accounts", s.bankAccounts)
		private.Post("/v1/bank/accounts", s.openBankAccount)
		private.Get("/v1/bank/transfers", s.bankTransfers)
		private.Post("/v1/bank/transfers", s.createBankTransfer)
		private.Get("/v1/payouts", s.payouts)
		private.Post("/v1/payouts", s.createPayout)
		private.Post("/v1/bank/transfers/{id}/sandbox-result", s.sandboxBankResult)
		private.Get("/v1/mojaloop/transfers", s.mojaloopTransfers)
		private.Post("/v1/mojaloop/transfers", s.createMojaloopTransfer)
		private.Get("/v1/cards", s.customerCards)
		private.Post("/v1/cards", s.issueCard)
		private.Patch("/v1/cards/{id}/controls", s.updateCardControls)
		private.Get("/v1/card-authorizations", s.cardAuthorizations)
		private.Post("/v1/cards/{id}/authorizations", s.authorizeCard)
		private.Get("/v1/card-disputes", s.cardDisputes)
		private.Post("/v1/card-disputes", s.createCardDispute)
		private.Get("/v1/invoices", s.invoices)
		private.Post("/v1/invoices", s.createInvoice)
		private.Post("/v1/invoices/{id}/sandbox-pay", s.payInvoice)
		private.Get("/v1/expenses/report", s.expenseReport)
		private.Post("/v1/expenses", s.createExpense)
		private.Get("/v1/checkouts", s.checkouts)
		private.Post("/v1/checkouts", s.createCheckout)
		private.Post("/v1/checkouts/{id}/sandbox-settle", s.settleCheckout)
		private.Get("/v1/refunds", s.refunds)
		private.Post("/v1/refunds", s.createRefund)
		private.Get("/v1/accounting/export", s.accountingExport)
		private.Get("/v1/branches", s.branches)
		private.Get("/v1/notifications", s.notifications)
		private.Post("/v1/notifications/{id}/read", s.readNotification)
		private.Post("/v1/kyc/screening", s.startScreening)
		private.Get("/v1/privacy/export", s.privacyExport)
		private.Post("/v1/channels/whatsapp/link-code", s.createLinkCode)
		private.Get("/v1/channels/whatsapp/status", s.whatsAppStatus)
		private.Post("/v1/channels/whatsapp/simulate", s.simulateWhatsApp)

		private.With(s.requireRole("compliance_analyst")).Get("/v1/ops/compliance/cases", s.complianceCases)
		private.With(s.requireRole("compliance_analyst")).Post("/v1/ops/compliance/cases", s.createComplianceCase)
		private.With(s.requireRole("compliance_analyst"), s.requireStepUp).Patch("/v1/ops/compliance/cases/{id}", s.reviewComplianceCase)
		private.With(s.requireRole("teller")).Get("/v1/ops/branch/orders", s.branchOrders)
		private.With(s.requireRole("teller"), s.requireStepUp).Post("/v1/ops/branch/orders", s.createBranchOrder)
		private.With(s.requireRole("treasury")).Get("/v1/ops/reconciliation/runs", s.reconciliationRuns)
		private.With(s.requireRole("treasury")).Get("/v1/ops/reconciliation/breaks", s.reconciliationBreaks)
		private.With(s.requireRole("treasury"), s.requireStepUp).Post("/v1/ops/reconciliation/runs", s.runReconciliation)
		private.With(s.requireRole("treasury"), s.requireStepUp).Post("/v1/ops/reconciliation/breaks/{id}/resolve", s.resolveReconciliationBreak)
		private.With(s.requireRole("treasury"), s.requireStepUp).Post("/v1/ops/cards/authorizations/{id}/finalize", s.finalizeCardAuthorization)
		private.With(s.requireRole("treasury"), s.requireStepUp).Post("/v1/ops/cards/disputes/{id}/resolve", s.resolveCardDispute)
		private.With(s.requireRole("sre")).Get("/v1/ops/audit", s.auditRecords)
		private.With(s.requireRole("treasury"), s.requireStepUp).Post("/v1/ops/exchange/mark-risk", s.runRiskMarking)
		private.With(s.requireRole("ops_admin")).Get("/v1/ops/feature-flags", s.featureFlags)
		private.With(s.requireRole("ops_admin"), s.requireStepUp).Patch("/v1/ops/feature-flags/{key}", s.updateFeatureFlag)
	})
	return router
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.pool.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database_unavailable", "Database is unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "api", "environment": s.cfg.Environment})
}

func (s *Server) demoAuth(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AllowDemoAuth {
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
		return
	}
	session, err := s.auth.IssueDemo(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "auth_failed", "Could not create sandbox session")
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := s.auth.UserFromAuthorization(r.Context(), r.Header.Get("Authorization"))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Valid authentication is required")
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type userContextKey struct{}

func currentUser(r *http.Request) domain.User {
	return r.Context().Value(userContextKey{}).(domain.User)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, currentUser(r))
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	dashboard, err := s.ledger.Dashboard(r.Context(), currentUser(r), s.cfg.Environment)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "dashboard_failed", "Could not load dashboard")
		return
	}
	dashboard.User = currentUser(r)
	writeJSON(w, http.StatusOK, dashboard)
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	items, err := s.ledger.Activity(r.Context(), currentUser(r).ID, 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "activity_failed", "Could not load activity")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createQuote(w http.ResponseWriter, r *http.Request) {
	var input domain.QuoteRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid quote request")
		return
	}
	quote, err := s.ledger.CreateQuote(r.Context(), currentUser(r).ID, input.Asset, input.Network, input.FundingAmountMinor)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, quote)
}

func (s *Server) createConversion(w http.ResponseWriter, r *http.Request) {
	var input domain.ConversionRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid conversion request")
		return
	}
	channel := "pwa"
	if r.Header.Get("X-Client-Platform") == "mobile" {
		channel = "mobile"
	}
	var conversion domain.Conversion
	var err error
	if s.workflows != nil {
		conversion, err = s.workflows.ExecuteConversion(r.Context(), workflows.ConversionInput{UserID: currentUser(r).ID, Request: input, Channel: channel})
	} else {
		conversion, err = s.ledger.CreateConversion(r.Context(), currentUser(r).ID, input, channel)
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, conversion)
}

func (s *Server) wallets(w http.ResponseWriter, r *http.Request) {
	items, err := s.ledger.Wallets(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "wallets_failed", "Could not load wallets")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createWallet(w http.ResponseWriter, r *http.Request) {
	var input domain.WalletRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid wallet request")
		return
	}
	wallet, err := s.ledger.CreateWallet(r.Context(), currentUser(r).ID, input)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wallet)
}

func (s *Server) createLinkCode(w http.ResponseWriter, r *http.Request) {
	code, expiresAt, err := s.whatsapp.CreateLinkCode(r.Context(), currentUser(r).ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "link_code_failed", "Could not create link code")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"code": code, "expiresAt": expiresAt})
}

func (s *Server) whatsAppStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"liveConfigured": s.cfg.WhatsAppLive(), "environment": s.cfg.Environment,
		"webhookPath": "/v1/whatsapp/webhook", "graphVersion": s.cfg.WhatsAppGraphVersion,
	})
}

type simulationRequest struct {
	PhoneNumber string `json:"phoneNumber"`
	Message     string `json:"message"`
}

func (s *Server) simulateWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Environment != "sandbox" {
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
		return
	}
	var input simulationRequest
	if err := decodeJSON(w, r, &input); err != nil || !strings.HasPrefix(input.PhoneNumber, "+") || strings.TrimSpace(input.Message) == "" {
		writeError(w, http.StatusBadRequest, "validation", "A valid phone number and message are required")
		return
	}
	result, err := s.whatsapp.Handle(r.Context(), input.PhoneNumber, input.Message, "sim-"+time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "simulation_failed", "Could not process WhatsApp simulation")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) verifyWhatsApp(w http.ResponseWriter, r *http.Request) {
	if s.cfg.WhatsAppVerifyToken == "" {
		writeError(w, http.StatusServiceUnavailable, "not_configured", "WhatsApp verification is not configured")
		return
	}
	if r.URL.Query().Get("hub.mode") != "subscribe" || r.URL.Query().Get("hub.verify_token") != s.cfg.WhatsAppVerifyToken {
		writeError(w, http.StatusForbidden, "forbidden", "Verification failed")
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(r.URL.Query().Get("hub.challenge")))
}

type cloudPayload struct {
	Entry []struct {
		Changes []struct {
			Value struct {
				Messages []struct {
					ID   string `json:"id"`
					From string `json:"from"`
					Type string `json:"type"`
					Text struct {
						Body string `json:"body"`
					} `json:"text"`
				} `json:"messages"`
			} `json:"value"`
		} `json:"changes"`
	} `json:"entry"`
}

func (s *Server) receiveWhatsApp(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Webhook body is too large")
		return
	}
	if !s.whatsapp.ValidSignature(body, r.Header.Get("X-Hub-Signature-256")) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Webhook signature is invalid")
		return
	}
	var payload cloudPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid webhook payload")
		return
	}
	for _, entry := range payload.Entry {
		for _, change := range entry.Changes {
			for _, message := range change.Value.Messages {
				if message.Type != "text" {
					continue
				}
				if _, err := s.whatsapp.Handle(r.Context(), "+"+strings.TrimPrefix(message.From, "+"), message.Text.Body, message.ID); err != nil {
					writeError(w, http.StatusInternalServerError, "processing_failed", "Could not process message")
					return
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"received": true})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return nil
}

func writeDomainError(w http.ResponseWriter, err error) {
	var domainError *domain.DomainError
	if errors.As(err, &domainError) {
		status := http.StatusBadRequest
		switch domainError.Code {
		case "not_found":
			status = http.StatusNotFound
		case "insufficient_funds", "quote_used", "quote_expired", "risk_review":
			status = http.StatusConflict
		case "risk_block":
			status = http.StatusForbidden
		case "risk_unavailable":
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, domainError.Code, domainError.Message)
		return
	}
	log.Printf("request failed: %v", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "Request could not be completed")
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/banking"
	"github.com/munisp/cryptoengine/apps/api/internal/branch"
	"github.com/munisp/cryptoengine/apps/api/internal/business"
	"github.com/munisp/cryptoengine/apps/api/internal/cards"
	"github.com/munisp/cryptoengine/apps/api/internal/compliance"
	"github.com/munisp/cryptoengine/apps/api/internal/events"
	"github.com/munisp/cryptoengine/apps/api/internal/httpapi"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/mojaloop"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/reconciliation"
	"github.com/munisp/cryptoengine/apps/api/internal/risk"
	"github.com/munisp/cryptoengine/apps/api/internal/tigerbeetle"
	"github.com/munisp/cryptoengine/apps/api/internal/wallet"
	"github.com/munisp/cryptoengine/apps/api/internal/whatsapp"
	"github.com/munisp/cryptoengine/apps/api/internal/workflows"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func validateProduction(cfg platform.Config) error {
	if !cfg.Production() {
		return nil
	}
	if cfg.DatabaseURL == "" {
		return errors.New("DATABASE_URL must be configured in production")
	}
	if cfg.OIDCIssuer == "" || cfg.OIDCAudience == "" || cfg.OIDCJWKSURL == "" {
		return errors.New("OIDC_ISSUER, OIDC_AUDIENCE, and OIDC_JWKS_URL must be configured in production")
	}
	if cfg.TemporalAddress == "" {
		return errors.New("TEMPORAL_ADDRESS must be configured in production")
	}
	if len(cfg.KafkaBrokers) == 0 && cfg.DaprHTTPEndpoint == "" {
		return errors.New("KAFKA_BROKERS or DAPR_HTTP_ENDPOINT must be configured in production")
	}
	if cfg.BankAPIURL == "" || cfg.CardAPIURL == "" || cfg.ScreeningAPIURL == "" || cfg.ChainRelayURL == "" {
		return errors.New("live bank, card, screening, and blockchain relay adapters must be configured in production")
	}
	if cfg.BankWebhookSecret == "" || cfg.CardWebhookSecret == "" || cfg.RampWebhookSecret == "" {
		return errors.New("provider webhook secrets must be configured in production")
	}
	if cfg.LedgerBackend == "tigerbeetle" && (cfg.TigerBeetleAddresses == "" || cfg.TigerBeetleClusterID == "") {
		return errors.New("TIGERBEETLE_ADDRESSES and TIGERBEETLE_CLUSTER_ID are required for the TigerBeetle backend")
	}
	if cfg.MojaloopAPIURL != "" && cfg.MojaloopCallbackSecret == "" {
		return errors.New("MOJALOOP_CALLBACK_SECRET is required when the Mojaloop connector is enabled")
	}
	return nil
}

func run() error {
	cfg := platform.LoadConfig()
	if cfg.Environment == "production" && cfg.JWTSecret == "local-sandbox-only-change-me" && cfg.OIDCJWKSURL == "" {
		return errors.New("AUTH_JWT_SECRET must be configured in production")
	}
	if err := validateProduction(cfg); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	db, err := platform.OpenDatabase(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := platform.WaitForDatabase(ctx, db); err != nil {
		return err
	}
	if cfg.Environment == "sandbox" {
		if err := db.SeedSandbox(ctx); err != nil {
			return fmt.Errorf("seed sandbox: %w", err)
		}
	}
	riskClient := risk.NewClient(cfg.RiskServiceURL)
	ledgerService := ledger.NewService(db.Pool, riskClient)
	var kafkaPublisher *events.KafkaPublisher
	if len(cfg.KafkaBrokers) > 0 {
		kafkaPublisher = events.NewKafkaPublisher(cfg.KafkaBrokers, cfg.KafkaTopicPrefix)
		ledgerService.SetPublisher(kafkaPublisher)
		defer kafkaPublisher.Close()
	} else if cfg.DaprHTTPEndpoint != "" {
		ledgerService.SetPublisher(events.DaprPublisher{Endpoint: cfg.DaprHTTPEndpoint, PubSub: cfg.DaprPubSub, Prefix: cfg.KafkaTopicPrefix})
	}
	auth := platform.NewAuthService(db.Pool, cfg.JWTSecret, cfg.OIDC())
	whatsApp := whatsapp.NewService(db.Pool, ledgerService, cfg)
	bank := adapters.NewBank(cfg.BankProvider, cfg.BankAPIURL, cfg.BankAPIToken)
	issuer := adapters.NewCards(cfg.CardProvider, cfg.CardAPIURL, cfg.CardAPIToken)
	bankingService := banking.NewService(db.Pool, bank)
	cardsService := cards.NewService(db.Pool, issuer)
	checkoutMode := "simulator"
	if cfg.Production() {
		checkoutMode = "live"
	}
	businessService := business.NewService(db.Pool, checkoutMode)
	branchService := branch.NewService(db.Pool, adapters.NewBTCPay(cfg.BTCPayURL, cfg.BTCPayStoreID, cfg.BTCPayAPIKey))
	complianceService := compliance.NewService(db.Pool, adapters.NewScreening(cfg.ScreeningAPIURL, cfg.ScreeningAPIToken))
	walletService := wallet.NewService(db.Pool, adapters.NewChain(cfg.ChainRelayURL, cfg.ChainRelayToken), cfg.Environment == "sandbox")
	reconciliationService := reconciliation.NewService(db.Pool, cfg.Environment == "sandbox")
	mojaloopService := mojaloop.NewService(db.Pool, adapters.NewMojaloop(cfg.MojaloopAPIURL, cfg.MojaloopAPIToken, cfg.Environment == "sandbox"), cfg.MojaloopCallbackSecret)
	var workflowClient *workflows.Client
	if cfg.TemporalAddress != "" {
		workflowClient, err = workflows.Dial(cfg.TemporalAddress, cfg.TemporalNamespace)
		if err != nil {
			return fmt.Errorf("connect Temporal: %w", err)
		}
		defer workflowClient.Close()
	}
	var projector *tigerbeetle.Projector
	if cfg.LedgerBackend == "tigerbeetle" {
		projector, err = tigerbeetle.NewProjector(db.Pool, cfg.TigerBeetleClusterID, cfg.TigerBeetleAddresses)
		if err != nil {
			return fmt.Errorf("connect TigerBeetle: %w", err)
		}
		defer projector.Close()
		go func() {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if _, err := projector.SyncOnce(ctx); err != nil {
						log.Printf("TigerBeetle projection: %v", err)
					}
				}
			}
		}()
	}
	apiServer := httpapi.NewServer(cfg, db.Pool, auth, ledgerService, whatsApp)
	apiServer.SetPlatformServices(httpapi.PlatformServices{
		Banking: bankingService, Cards: cardsService, Business: businessService,
		Branch: branchService, Compliance: complianceService, Wallet: walletService,
		Reconciliation: reconciliationService, Mojaloop: mojaloopService, Workflows: workflowClient,
	})
	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           apiServer.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      70 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := ledgerService.DispatchOutboxOnce(ctx); err != nil {
					log.Printf("outbox dispatch: %v", err)
				}
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := businessService.GenerateRecurring(ctx); err != nil {
					log.Printf("recurring invoices: %v", err)
				}
			}
		}
	}()
	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("Anytime API listening on %s (%s)", server.Addr, cfg.Environment)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

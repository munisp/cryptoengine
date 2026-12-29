package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/munisp/cryptoengine/apps/api/internal/adapters"
	"github.com/munisp/cryptoengine/apps/api/internal/banking"
	"github.com/munisp/cryptoengine/apps/api/internal/compliance"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/reconciliation"
	"github.com/munisp/cryptoengine/apps/api/internal/risk"
	"github.com/munisp/cryptoengine/apps/api/internal/workflows"
	"go.temporal.io/sdk/worker"
)

func main() {
	cfg := platform.LoadConfig()
	if cfg.Production() && (cfg.RampProvider == "" || cfg.RampAPIURL == "" || cfg.RampAPIToken == "") {
		log.Fatal("RAMP_PROVIDER, RAMP_API_URL, and RAMP_API_TOKEN are required for the production workflow worker")
	}
	if cfg.TemporalAddress == "" {
		log.Fatal("TEMPORAL_ADDRESS is required for the workflow worker")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	db, err := platform.OpenDatabase(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if cfg.Environment == "sandbox" {
		if err := db.SeedSandbox(ctx); err != nil {
			log.Fatal(err)
		}
	}
	ledgerService := ledger.NewService(db.Pool, risk.NewClient(cfg.RiskServiceURL))
	if cfg.RampAPIURL != "" {
		ledgerService.SetRampRouter(adapters.NewRampRouter(adapters.NewHTTPRamp(cfg.RampProvider, cfg.RampAPIURL, cfg.RampAPIToken)))
	}
	bankingService := banking.NewService(db.Pool, adapters.NewBank(cfg.BankProvider, cfg.BankAPIURL, cfg.BankAPIToken))
	complianceService := compliance.NewService(db.Pool, adapters.NewScreening(cfg.ScreeningAPIURL, cfg.ScreeningAPIToken))
	reconciliationService := reconciliation.NewService(db.Pool, cfg.Environment == "sandbox")
	connection, err := workflows.Dial(cfg.TemporalAddress, cfg.TemporalNamespace)
	if err != nil {
		log.Fatal(err)
	}
	defer connection.Close()
	moneyWorker := worker.New(connection.Raw(), workflows.TaskQueue, worker.Options{})
	moneyWorker.RegisterWorkflow(workflows.ConversionSaga)
	moneyWorker.RegisterWorkflow(workflows.OnboardingSaga)
	moneyWorker.RegisterWorkflow(workflows.AchTransferSaga)
	moneyWorker.RegisterWorkflow(workflows.CardOrderWorkflow)
	moneyWorker.RegisterWorkflow(workflows.ReconciliationWorkflow)
	moneyWorker.RegisterActivity(workflows.NewActivities(ledgerService, bankingService, complianceService, reconciliationService))
	log.Printf("Anytime workflow worker listening on task queue %s", workflows.TaskQueue)
	if err := moneyWorker.Run(worker.InterruptCh()); err != nil {
		log.Fatal(err)
	}
}

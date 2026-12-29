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

	"github.com/munisp/cryptoengine/apps/api/internal/httpapi"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
	"github.com/munisp/cryptoengine/apps/api/internal/risk"
	"github.com/munisp/cryptoengine/apps/api/internal/whatsapp"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg := platform.LoadConfig()
	if cfg.Environment == "production" && cfg.JWTSecret == "local-sandbox-only-change-me" {
		return errors.New("AUTH_JWT_SECRET must be configured in production")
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
	auth := platform.NewAuthService(db.Pool, cfg.JWTSecret)
	whatsApp := whatsapp.NewService(db.Pool, ledgerService, cfg)
	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           httpapi.NewServer(cfg, db.Pool, auth, ledgerService, whatsApp).Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		ticker := time.NewTicker(time.Second)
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

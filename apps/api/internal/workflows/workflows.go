package workflows

import (
	"context"
	"fmt"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/banking"
	"github.com/munisp/cryptoengine/apps/api/internal/compliance"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/ledger"
	"github.com/munisp/cryptoengine/apps/api/internal/reconciliation"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const TaskQueue = "anytime-money"

type ConversionInput struct {
	UserID  string
	Request domain.ConversionRequest
	Channel string
}

type ACHInput struct {
	TransferID string `json:"transferId"`
}

type OnboardingInput struct {
	UserID string `json:"userId"`
}

type CardOrderInput struct {
	CardID string `json:"cardId"`
}

type ReconciliationInput struct {
	Request domain.ReconciliationRequest
}

type Activities struct {
	ledger         *ledger.Service
	banking        *banking.Service
	compliance     *compliance.Service
	reconciliation *reconciliation.Service
}

func NewActivities(ledgerService *ledger.Service, bankingService *banking.Service, complianceService *compliance.Service, reconciliationService *reconciliation.Service) *Activities {
	return &Activities{ledger: ledgerService, banking: bankingService, compliance: complianceService, reconciliation: reconciliationService}
}

func (a *Activities) ExecuteConversion(ctx context.Context, input ConversionInput) (domain.Conversion, error) {
	return a.ledger.CreateConversion(ctx, input.UserID, input.Request, input.Channel)
}

func (a *Activities) ScreenCustomer(ctx context.Context, input OnboardingInput) (domain.ComplianceCase, error) {
	return a.compliance.StartScreening(ctx, input.UserID)
}

func (a *Activities) OpenBankAccount(ctx context.Context, input OnboardingInput) (domain.BankAccount, error) {
	return a.banking.OpenAccount(ctx, input.UserID)
}

func (a *Activities) RunReconciliation(ctx context.Context, input ReconciliationInput) (domain.ReconciliationRun, error) {
	return a.reconciliation.Run(ctx, input.Request)
}

func activityContext(ctx workflow.Context) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 45 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: 15 * time.Second, MaximumAttempts: 4},
	})
}

func ConversionSaga(ctx workflow.Context, input ConversionInput) (domain.Conversion, error) {
	var result domain.Conversion
	err := workflow.ExecuteActivity(activityContext(ctx), (*Activities).ExecuteConversion, input).Get(ctx, &result)
	return result, err
}

func OnboardingSaga(ctx workflow.Context, input OnboardingInput) error {
	ctx = activityContext(ctx)
	var kycCase domain.ComplianceCase
	if err := workflow.ExecuteActivity(ctx, (*Activities).ScreenCustomer, input).Get(ctx, &kycCase); err != nil {
		return err
	}
	var review domain.CaseReviewRequest
	signal := workflow.GetSignalChannel(ctx, "kyc-review")
	selector := workflow.NewSelector(ctx)
	selector.AddReceive(signal, func(channel workflow.ReceiveChannel, _ bool) { channel.Receive(ctx, &review) })
	selector.AddFuture(workflow.NewTimer(ctx, 72*time.Hour), func(workflow.Future) {})
	selector.Select(ctx)
	if review.Status != "approved" {
		return temporal.NewApplicationError("KYC review did not approve onboarding", "KYC_NOT_APPROVED")
	}
	var account domain.BankAccount
	return workflow.ExecuteActivity(ctx, (*Activities).OpenBankAccount, input).Get(ctx, &account)
}

func AchTransferSaga(ctx workflow.Context, input ACHInput) error {
	var outcome string
	signal := workflow.GetSignalChannel(ctx, "bank-result")
	selector := workflow.NewSelector(ctx)
	selector.AddReceive(signal, func(channel workflow.ReceiveChannel, _ bool) { channel.Receive(ctx, &outcome) })
	selector.AddFuture(workflow.NewTimer(ctx, 72*time.Hour), func(workflow.Future) { outcome = "timeout" })
	selector.Select(ctx)
	if outcome != "settled" {
		return temporal.NewApplicationError(fmt.Sprintf("ACH lifecycle ended with %s", outcome), "ACH_NOT_SETTLED", outcome)
	}
	return nil
}

func CardOrderWorkflow(ctx workflow.Context, input CardOrderInput) error {
	var status string
	signal := workflow.GetSignalChannel(ctx, "card-activated")
	selector := workflow.NewSelector(ctx)
	selector.AddReceive(signal, func(channel workflow.ReceiveChannel, _ bool) { channel.Receive(ctx, &status) })
	selector.AddFuture(workflow.NewTimer(ctx, 30*24*time.Hour), func(workflow.Future) { status = "timeout" })
	selector.Select(ctx)
	if status != "active" {
		return temporal.NewApplicationError("Card was not activated", "CARD_NOT_ACTIVE", status)
	}
	return nil
}

func ReconciliationWorkflow(ctx workflow.Context, input ReconciliationInput) (domain.ReconciliationRun, error) {
	var result domain.ReconciliationRun
	err := workflow.ExecuteActivity(activityContext(ctx), (*Activities).RunReconciliation, input).Get(ctx, &result)
	return result, err
}

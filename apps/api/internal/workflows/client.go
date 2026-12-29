package workflows

import (
	"context"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"go.temporal.io/sdk/client"
)

type Client struct {
	temporal client.Client
}

func Dial(address, namespace string) (*Client, error) {
	connection, err := client.Dial(client.Options{HostPort: address, Namespace: namespace})
	if err != nil {
		return nil, err
	}
	return &Client{temporal: connection}, nil
}

func (c *Client) Close() {
	if c != nil && c.temporal != nil {
		c.temporal.Close()
	}
}

func (c *Client) ExecuteConversion(ctx context.Context, input ConversionInput) (domain.Conversion, error) {
	var result domain.Conversion
	options := client.StartWorkflowOptions{ID: "conversion:" + input.UserID + ":" + input.Request.IdempotencyKey, TaskQueue: TaskQueue}
	run, err := c.temporal.ExecuteWorkflow(ctx, options, ConversionSaga, input)
	if err != nil {
		return result, err
	}
	if err := run.Get(ctx, &result); err != nil {
		return result, domain.NewError("workflow_failed", "Conversion workflow failed; check workflow status before retrying")
	}
	return result, nil
}

func (c *Client) StartACH(ctx context.Context, transferID string) error {
	_, err := c.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "ach-" + transferID, TaskQueue: TaskQueue}, AchTransferSaga, ACHInput{TransferID: transferID})
	return err
}

func (c *Client) SignalACH(ctx context.Context, transferID, outcome string) error {
	return c.temporal.SignalWorkflow(ctx, "ach-"+transferID, "", "bank-result", outcome)
}

func (c *Client) StartCardOrder(ctx context.Context, cardID string) error {
	_, err := c.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "card-order-" + cardID, TaskQueue: TaskQueue}, CardOrderWorkflow, CardOrderInput{CardID: cardID})
	return err
}

func (c *Client) StartOnboarding(ctx context.Context, userID string) error {
	_, err := c.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "onboarding-" + userID, TaskQueue: TaskQueue}, OnboardingSaga, OnboardingInput{UserID: userID})
	return err
}

func (c *Client) SignalKYC(ctx context.Context, userID string, review domain.CaseReviewRequest) error {
	return c.temporal.SignalWorkflow(ctx, "onboarding-"+userID, "", "kyc-review", review)
}

func (c *Client) ExecuteReconciliation(ctx context.Context, input ReconciliationInput) (domain.ReconciliationRun, error) {
	var result domain.ReconciliationRun
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	run, err := c.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "reconciliation-" + time.Now().UTC().Format("20060102T150405.000000000"), TaskQueue: TaskQueue}, ReconciliationWorkflow, input)
	if err != nil {
		return result, err
	}
	err = run.Get(ctx, &result)
	return result, err
}

func (c *Client) Raw() client.Client { return c.temporal }

package adapters

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/munisp/cryptoengine/apps/api/internal/domain"
)

type MojaloopPort interface {
	Name() string
	Mode() string
	Prepare(context.Context, string, domain.MojaloopTransferRequest, string) (string, error)
}

type SimulatorMojaloop struct{}

func (SimulatorMojaloop) Name() string { return "mojaloop-simulator" }
func (SimulatorMojaloop) Mode() string { return "simulator" }
func (SimulatorMojaloop) Prepare(_ context.Context, _ string, _ domain.MojaloopTransferRequest, transferID string) (string, error) {
	return "mojaloop:" + transferID, nil
}

type HTTPMojaloop struct {
	HTTP HTTPClient
}

func (a HTTPMojaloop) Name() string { return "mojaloop" }
func (a HTTPMojaloop) Mode() string { return "live" }

func mojaloopMajorAmount(minor uint64) string {
	whole := strconv.FormatUint(minor/100, 10)
	fraction := minor % 100
	if fraction == 0 {
		return whole
	}
	return fmt.Sprintf("%s.%02d", whole, fraction)
}

func (a HTTPMojaloop) Prepare(ctx context.Context, userID string, input domain.MojaloopTransferRequest, transferID string) (string, error) {
	amount := map[string]string{"currency": input.Currency, "amount": mojaloopMajorAmount(input.AmountMinor)}
	quote := map[string]any{
		"quoteId": transferID, "transactionId": transferID, "amountType": "SEND", "amount": amount,
		"payer":           map[string]any{"partyIdInfo": map[string]string{"partyIdType": "MSISDN", "partyIdentifier": userID}},
		"payee":           map[string]any{"partyIdInfo": map[string]string{"partyIdType": "MSISDN", "partyIdentifier": input.PayeePartyID, "fspId": input.PayeeFSPID}},
		"transactionType": map[string]string{"scenario": "TRANSFER", "initiator": "PAYER", "initiatorType": "CONSUMER"},
	}
	var quoteResult struct {
		IlpPacket  string `json:"ilpPacket"`
		Condition  string `json:"condition"`
		Expiration string `json:"expiration"`
	}
	if err := a.HTTP.call(ctx, http.MethodPost, "/quotes", quote, &quoteResult, input.IdempotencyKey+":quote"); err != nil {
		return "", err
	}
	if quoteResult.IlpPacket == "" || quoteResult.Condition == "" || quoteResult.Expiration == "" {
		return "", fmt.Errorf("%w: incomplete Mojaloop quote", ErrProvider)
	}
	var transferResult struct {
		TransferState string `json:"transferState"`
	}
	err := a.HTTP.call(ctx, http.MethodPost, "/transfers", map[string]string{
		"transferId": transferID, "ilpPacket": quoteResult.IlpPacket,
		"condition": quoteResult.Condition, "expiration": quoteResult.Expiration,
	}, &transferResult, input.IdempotencyKey+":transfer")
	if err != nil {
		return "", err
	}
	if transferResult.TransferState != "" && transferResult.TransferState != "RESERVED" {
		return "", fmt.Errorf("%w: unexpected transfer state %s", ErrProvider, transferResult.TransferState)
	}
	return "mojaloop:" + transferID, nil
}

func NewMojaloop(baseURL, token string, sandbox bool) MojaloopPort {
	if sandbox && baseURL == "" {
		return SimulatorMojaloop{}
	}
	return HTTPMojaloop{HTTP: HTTPClient{BaseURL: baseURL, Token: token, Client: &http.Client{Timeout: 15 * time.Second}}}
}

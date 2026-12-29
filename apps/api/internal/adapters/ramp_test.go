package adapters

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

type stubRamp struct {
	provider     string
	mode         string
	quote        RampQuote
	quoteErr     error
	execution    RampExecution
	executeCalls int
}

func (s *stubRamp) Name() string { return s.provider }
func (s *stubRamp) Mode() string { return s.mode }
func (s *stubRamp) Quote(context.Context, RampQuoteRequest) (RampQuote, error) {
	return s.quote, s.quoteErr
}
func (s *stubRamp) Execute(context.Context, RampExecuteRequest) (RampExecution, error) {
	s.executeCalls++
	return s.execution, nil
}

func executableRampQuote(provider string, total uint64) RampQuote {
	return RampQuote{
		ProviderQuoteReference: provider + "-quote",
		VendorFeeMinor:         100,
		PlatformFeeMinor:       300,
		NetworkFeeMinor:        total - 400,
		TotalFeeMinor:          total,
		PayoutMinor:            10_000 - total,
	}
}

func TestSandboxRampRouterPreservesBestTotalFee(t *testing.T) {
	quote, candidates, err := NewSandboxRampRouter().BestQuote(context.Background(), RampQuoteRequest{
		Asset: "USDC", Network: "ethereum", FundingMinor: 10_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Provider != "sandbox-ramp" || quote.ProviderMode != "simulator" || quote.TotalFeeMinor != 650 || quote.PayoutMinor != 9_350 {
		t.Fatalf("unexpected best quote: %+v", quote)
	}
	if candidates != 2 || quote.ProviderQuoteReference == "" {
		t.Fatalf("missing routing evidence: candidates=%d quote=%+v", candidates, quote)
	}
}

func TestRampRouterUsesProviderNameForDeterministicTies(t *testing.T) {
	zeta := &stubRamp{provider: "zeta", mode: "live", quote: executableRampQuote("zeta", 650)}
	alpha := &stubRamp{provider: "alpha", mode: "live", quote: executableRampQuote("alpha", 650)}
	quote, candidates, err := NewRampRouter(zeta, alpha).BestQuote(context.Background(), RampQuoteRequest{Network: "ethereum", FundingMinor: 10_000})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Provider != "alpha" || candidates != 2 {
		t.Fatalf("tie was not deterministic: %+v candidates=%d", quote, candidates)
	}
}

func TestRampRouterRejectsMalformedAndOverflowingQuotes(t *testing.T) {
	overflow := executableRampQuote("overflow", 650)
	overflow.VendorFeeMinor = ^uint64(0)
	overflow.PlatformFeeMinor = 1
	overflow.NetworkFeeMinor = 0
	overflow.TotalFeeMinor = 0
	overflow.PayoutMinor = 10_000

	missingReference := executableRampQuote("missing", 650)
	missingReference.ProviderQuoteReference = " "
	badPayout := executableRampQuote("payout", 650)
	badPayout.PayoutMinor++
	badSum := executableRampQuote("sum", 650)
	badSum.TotalFeeMinor++
	unexecutable := executableRampQuote("unexecutable", 650)
	unexecutable.TotalFeeMinor = 10_000
	unexecutable.PayoutMinor = 0

	for name, quote := range map[string]RampQuote{
		"overflow": overflow, "missing reference": missingReference, "bad payout": badPayout,
		"bad fee sum": badSum, "unexecutable": unexecutable,
	} {
		t.Run(name, func(t *testing.T) {
			provider := &stubRamp{provider: "invalid", mode: "live", quote: quote}
			if _, _, err := NewRampRouter(provider).BestQuote(context.Background(), RampQuoteRequest{FundingMinor: 10_000}); err == nil {
				t.Fatalf("invalid quote was accepted: %+v", quote)
			}
		})
	}

	failed := &stubRamp{provider: "failed", quoteErr: errors.New("offline")}
	valid := &stubRamp{provider: "valid", mode: "live", quote: executableRampQuote("valid", 650)}
	quote, candidates, err := NewRampRouter(failed, valid).BestQuote(context.Background(), RampQuoteRequest{FundingMinor: 10_000})
	if err != nil || quote.Provider != "valid" || candidates != 1 {
		t.Fatalf("valid fallback was not selected: quote=%+v candidates=%d err=%v", quote, candidates, err)
	}
}

func TestHTTPRampStartsPendingAndDropsUntrustedSettlement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing provider authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/ramp/quotes":
			_, _ = fmt.Fprint(w, `{"providerQuoteReference":"live-quote-1","vendorFeeMinor":"100","platformFeeMinor":"300","networkFeeMinor":"250","totalFeeMinor":"650","payoutAmountMinor":"9350"}`)
		case "/v1/ramp/conversions":
			if r.Header.Get("Idempotency-Key") != "conversion-key-123" {
				t.Errorf("missing conversion idempotency key")
			}
			_, _ = fmt.Fprint(w, `{"providerReference":"live-execution-1","settlementReference":"untrusted-evidence","status":"completed"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	provider := NewHTTPRamp("live-test", server.URL, "test-token")
	router := NewRampRouter(provider)
	quote, candidates, err := router.BestQuote(context.Background(), RampQuoteRequest{FundingMinor: 10_000})
	if err != nil || candidates != 1 || quote.Provider != "live-test" || quote.ProviderMode != "live" {
		t.Fatalf("HTTP quote: %+v candidates=%d err=%v", quote, candidates, err)
	}
	execution, err := router.Execute(context.Background(), "live-test", RampExecuteRequest{IdempotencyKey: "conversion-key-123"})
	if err != nil {
		t.Fatal(err)
	}
	if execution.Status != "pending" || execution.ProviderReference != "live-execution-1" || execution.SettlementReference != "" {
		t.Fatalf("live response was trusted before callback: %+v", execution)
	}
}

func TestHTTPRampRejectsMalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"vendorFeeMinor":`)
	}))
	defer server.Close()
	provider := NewHTTPRamp("live-test", server.URL, "test-token")
	if _, err := provider.Quote(context.Background(), RampQuoteRequest{FundingMinor: 10_000}); err == nil {
		t.Fatal("malformed provider JSON was accepted")
	}
}

package tests

import (
	"testing"

	"github.com/munisp/cryptoengine/apps/api/internal/ledgercore"
)

func TestRustQuoteAndValidation(t *testing.T) {
	quote, err := ledgercore.CalculateQuote(10_000, 250)
	if err != nil {
		t.Fatal(err)
	}
	if quote.TotalFeeMinor != 650 || quote.PayoutMinor != 9_350 {
		t.Fatalf("unexpected quote: %+v", quote)
	}
	if !ledgercore.ValidateBalanced([]uint64{10_000}, []uint64{9_350, 100, 300, 250}) {
		t.Fatal("balanced conversion entries were rejected")
	}
	if !ledgercore.ValidateAddress("ethereum", "0x1111111111111111111111111111111111111111") {
		t.Fatal("valid ethereum address was rejected")
	}
	if ledgercore.ValidateAddress("ethereum", "not-an-address") {
		t.Fatal("invalid ethereum address was accepted")
	}
}

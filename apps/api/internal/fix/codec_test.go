package fix

import (
	"strings"
	"testing"
)

func TestCodecChecksumAndDecimalBoundaries(t *testing.T) {
	encoded := Encode([]Field{{Tag: "35", Value: "0"}, {Tag: "34", Value: "1"}, {Tag: "49", Value: "ANYTIME"}})
	message, err := Parse(encoded)
	if err != nil || message.Fields["35"] != "0" {
		t.Fatalf("valid FIX message did not parse: %v", message.Fields)
	}
	tampered := strings.Replace(encoded, "34=1", "34=2", 1)
	if _, err := Parse(tampered); err == nil {
		t.Fatal("tampered FIX checksum was accepted")
	}
	for input, expected := range map[string]uint64{"0.01": 1_000_000, "1": 100_000_000, "0.00000001": 1, ".5": 50_000_000, "0.": 0} {
		actual, err := parseDecimal(input)
		if err != nil || actual != expected {
			t.Fatalf("parseDecimal(%q)=%d,%v want %d", input, actual, err, expected)
		}
		if formatted := formatDecimal(actual); formatted != strings.TrimSuffix(strings.TrimRight(input, "0"), ".") && input != "0." && input != ".5" && input != "0.01" {
			t.Fatalf("unexpected decimal formatting for %q: %s", input, formatted)
		}
	}
	for _, invalid := range []string{"-1", "+1", "1e-8", "0.000000001", "abc", "184467440737.09551616"} {
		if _, err := parseDecimal(invalid); err == nil {
			t.Fatalf("invalid decimal %q was accepted", invalid)
		}
	}
}

func TestFIX50SP2NegotiationEnvelope(t *testing.T) {
	encoded := EncodeVersion("FIX.5.0SP2", []Field{{Tag: "35", Value: "V"}, {Tag: "262", Value: "md-request-1"}, {Tag: "1137", Value: "9"}})
	message, err := Parse(encoded)
	if err != nil || message.Version != "FIX.5.0SP2" || message.Fields["262"] != "md-request-1" {
		t.Fatalf("FIX 5.0 SP2 envelope failed: %+v err=%v", message, err)
	}
	if _, err := Parse(strings.Replace(encoded, "FIX.5.0SP2", "FIX.4.2", 1)); err == nil {
		t.Fatal("unsupported FIX version was accepted")
	}
}

func TestOrderInputMapsStopLimitExactly(t *testing.T) {
	input, err := orderInput(map[string]string{"11": "fix-stop-0001", "55": "BTC-USD", "54": "2", "38": "0.25", "40": "4", "44": "65000.125", "99": "64000", "59": "3"})
	if err != nil {
		t.Fatal(err)
	}
	if input.OrderType != "stop_limit" || input.Side != "sell" || input.QuantityAtomic != 25_000_000 ||
		input.LimitPriceTicks != 6_500_012_500_000 || input.StopPriceTicks != 6_400_000_000_000 || input.TimeInForce != "IOC" {
		t.Fatalf("stop-limit mapping lost exact values: %+v", input)
	}
}

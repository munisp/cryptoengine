package fix

import (
	"fmt"
	"strconv"
	"strings"
)

const atomicScale = uint64(100_000_000)

func parseDecimal(value string) (uint64, error) {
	if value == "" || strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") {
		return 0, fmt.Errorf("decimal value is required")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" && len(parts) == 1 {
		return 0, fmt.Errorf("invalid decimal value")
	}
	whole := parts[0]
	fraction := ""
	if len(parts) == 2 {
		fraction = parts[1]
	}
	if whole == "" {
		whole = "0"
	}
	if len(fraction) > 8 || !digits(whole) || fraction != "" && !digits(fraction) {
		return 0, fmt.Errorf("value exceeds eight-decimal precision")
	}
	digitsValue := strings.TrimLeft(whole+fraction+strings.Repeat("0", 8-len(fraction)), "0")
	if digitsValue == "" {
		return 0, nil
	}
	if len(digitsValue) > 19 {
		return 0, fmt.Errorf("value exceeds exact integer range")
	}
	parsed, err := strconv.ParseUint(digitsValue, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("value exceeds exact integer range")
	}
	return parsed, nil
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func formatDecimal(value uint64) string {
	whole := strconv.FormatUint(value/atomicScale, 10)
	fraction := strings.TrimRight(strconv.FormatUint(value%atomicScale+atomicScale, 10)[1:], "0")
	if fraction == "" {
		return whole
	}
	return whole + "." + fraction
}

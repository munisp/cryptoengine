package ledgercore

/*
#cgo CFLAGS: -I../../../ledger-core/include
#cgo LDFLAGS: -L../../../ledger-core/target/release -lledger_core -ldl -lpthread -lm
#include <stdlib.h>
#include "ledger_core.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

type Quote struct {
	VendorFeeMinor   uint64
	PlatformFeeMinor uint64
	NetworkFeeMinor  uint64
	TotalFeeMinor    uint64
	PayoutMinor      uint64
}

func CalculateQuote(fundingMinor, networkFeeMinor uint64) (Quote, error) {
	var result C.AnytimeQuote
	code := C.anytime_quote(C.uint64_t(fundingMinor), C.uint64_t(networkFeeMinor), &result)
	if code != 0 {
		return Quote{}, errors.New("funding amount is insufficient after fees")
	}
	return Quote{
		VendorFeeMinor:   uint64(result.vendor_fee_minor),
		PlatformFeeMinor: uint64(result.platform_fee_minor),
		NetworkFeeMinor:  networkFeeMinor,
		TotalFeeMinor:    uint64(result.total_fee_minor),
		PayoutMinor:      uint64(result.payout_minor),
	}, nil
}

func ValidateAddress(network, address string) bool {
	cNetwork := C.CString(network)
	cAddress := C.CString(address)
	defer C.free(unsafe.Pointer(cNetwork))
	defer C.free(unsafe.Pointer(cAddress))
	return bool(C.anytime_validate_address(cNetwork, cAddress))
}

func ValidateBalanced(debits, credits []uint64) bool {
	if len(debits) == 0 || len(credits) == 0 {
		return false
	}
	return bool(C.anytime_validate_balanced(
		(*C.uint64_t)(unsafe.Pointer(&debits[0])), C.size_t(len(debits)),
		(*C.uint64_t)(unsafe.Pointer(&credits[0])), C.size_t(len(credits)),
	))
}

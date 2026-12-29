#ifndef ANYTIME_LEDGER_CORE_H
#define ANYTIME_LEDGER_CORE_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef struct {
  uint64_t vendor_fee_minor;
  uint64_t platform_fee_minor;
  uint64_t total_fee_minor;
  uint64_t payout_minor;
} AnytimeQuote;

int32_t anytime_quote(uint64_t funding_minor, uint64_t network_fee_minor, AnytimeQuote *out);
bool anytime_validate_balanced(const uint64_t *debits, size_t debit_count,
                               const uint64_t *credits, size_t credit_count);
bool anytime_validate_address(const char *network, const char *address);

#endif

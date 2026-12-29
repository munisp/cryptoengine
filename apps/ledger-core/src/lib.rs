use std::ffi::CStr;
use std::os::raw::c_char;

#[repr(C)]
#[derive(Debug, Default, PartialEq, Eq)]
pub struct AnytimeQuote {
    pub vendor_fee_minor: u64,
    pub platform_fee_minor: u64,
    pub total_fee_minor: u64,
    pub payout_minor: u64,
}

fn is_base58(value: &str) -> bool {
    value.bytes().all(|b| b.is_ascii_alphanumeric() && !matches!(b, b'0' | b'O' | b'I' | b'l'))
}

/// Validates a network/address pair without ever handling key material.
/// This is syntactic validation only; chain-specific checksums belong in the
/// wallet certification layer before real payouts are enabled.
#[unsafe(no_mangle)]
pub extern "C" fn anytime_validate_address(network: *const c_char, address: *const c_char) -> bool {
    if network.is_null() || address.is_null() {
        return false;
    }
    let (network, address) = unsafe {
        let Ok(network) = CStr::from_ptr(network).to_str() else { return false };
        let Ok(address) = CStr::from_ptr(address).to_str() else { return false };
        (network, address)
    };
    match network {
        "ethereum" => {
            let bytes = address.as_bytes();
            bytes.len() == 42
                && bytes.starts_with(b"0x")
                && bytes[2..].iter().all(u8::is_ascii_hexdigit)
        }
        "solana" => (32..=44).contains(&address.len()) && is_base58(address),
        "tron" => address.len() == 34 && address.starts_with('T') && is_base58(address),
        _ => false,
    }
}

/// Applies the sandbox partner fee schedule in integer minor units.
/// Vendor: 1%; platform: 3%; network fee: supplied by the selected adapter.
#[unsafe(no_mangle)]
pub extern "C" fn anytime_quote(
    funding_minor: u64,
    network_fee_minor: u64,
    out: *mut AnytimeQuote,
) -> i32 {
    if out.is_null() || funding_minor == 0 {
        return -1;
    }
    let funding = funding_minor as u128;
    let vendor = funding / 100;
    let platform = funding * 3 / 100;
    let total = vendor + platform + network_fee_minor as u128;
    if total >= funding || total > u64::MAX as u128 {
        return -2;
    }
    let quote = AnytimeQuote {
        vendor_fee_minor: vendor as u64,
        platform_fee_minor: platform as u64,
        total_fee_minor: total as u64,
        payout_minor: (funding - total) as u64,
    };
    unsafe { out.write(quote) };
    0
}

/// Verifies that both sides contain entries, are non-zero in aggregate, and
/// balance exactly. Individual posting rules still require positive amounts.
#[unsafe(no_mangle)]
pub extern "C" fn anytime_validate_balanced(
    debits: *const u64,
    debit_count: usize,
    credits: *const u64,
    credit_count: usize,
) -> bool {
    if debits.is_null() || credits.is_null() || debit_count == 0 || credit_count == 0 {
        return false;
    }
    let (debits, credits) = unsafe {
        (
            std::slice::from_raw_parts(debits, debit_count),
            std::slice::from_raw_parts(credits, credit_count),
        )
    };
    if debits.contains(&0) || credits.contains(&0) {
        return false;
    }
    let debit_sum = debits.iter().map(|v| *v as u128).sum::<u128>();
    let credit_sum = credits.iter().map(|v| *v as u128).sum::<u128>();
    debit_sum > 0 && debit_sum == credit_sum
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn quote_is_exact_and_funded() {
        let mut quote = AnytimeQuote::default();
        assert_eq!(anytime_quote(10_000, 250, &mut quote), 0);
        assert_eq!(quote.vendor_fee_minor, 100);
        assert_eq!(quote.platform_fee_minor, 300);
        assert_eq!(quote.total_fee_minor, 650);
        assert_eq!(quote.payout_minor, 9_350);
    }

    #[test]
    fn quote_rejects_fee_exhaustion() {
        let mut quote = AnytimeQuote::default();
        assert_eq!(anytime_quote(100, 100, &mut quote), -2);
        assert_eq!(anytime_quote(0, 0, &mut quote), -1);
    }

    #[test]
    fn balanced_entries_are_enforced() {
        let debits = [100, 50];
        let credits = [125, 25];
        assert!(anytime_validate_balanced(debits.as_ptr(), 2, credits.as_ptr(), 2));
        assert!(!anytime_validate_balanced(debits.as_ptr(), 2, credits.as_ptr(), 1));
    }

    #[test]
    fn address_shapes_are_network_specific() {
        let ethereum = std::ffi::CString::new("ethereum").unwrap();
        let eth_address = std::ffi::CString::new("0x1111111111111111111111111111111111111111").unwrap();
        assert!(anytime_validate_address(ethereum.as_ptr(), eth_address.as_ptr()));
        let solana = std::ffi::CString::new("solana").unwrap();
        let sol_address = std::ffi::CString::new("11111111111111111111111111111111").unwrap();
        assert!(anytime_validate_address(solana.as_ptr(), sol_address.as_ptr()));
        assert!(!anytime_validate_address(solana.as_ptr(), eth_address.as_ptr()));
    }
}

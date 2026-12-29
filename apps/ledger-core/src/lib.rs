use sha3::{Digest, Keccak256};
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

fn is_evm_network(network: &str) -> bool {
    matches!(
        network,
        "ethereum" | "polygon" | "bsc" | "base" | "arbitrum" | "optimism" | "avalanche"
    )
}

/// Validates EIP-55 when an EVM address uses mixed case. All-lowercase and
/// all-uppercase forms remain valid as permitted by the ecosystem.
fn valid_evm_address(address: &str) -> bool {
    let Some(hex) = address.strip_prefix("0x") else {
        return false;
    };
    if hex.len() != 40 || !hex.bytes().all(|byte| byte.is_ascii_hexdigit()) {
        return false;
    }
    let lowercase = hex.to_ascii_lowercase();
    if hex == lowercase || hex == hex.to_ascii_uppercase() {
        return true;
    }
    let hash = Keccak256::digest(lowercase.as_bytes());
    let expected: String = lowercase
        .char_indices()
        .map(|(index, character)| {
            let nibble = if index % 2 == 0 {
                hash[index / 2] >> 4
            } else {
                hash[index / 2] & 0x0f
            };
            if character.is_ascii_alphabetic() && nibble >= 8 {
                character.to_ascii_uppercase()
            } else {
                character
            }
        })
        .collect();
    expected == hex
}

fn valid_solana_address(address: &str) -> bool {
    bs58::decode(address)
        .into_vec()
        .is_ok_and(|decoded| decoded.len() == 32)
}

fn valid_tron_address(address: &str) -> bool {
    bs58::decode(address)
        .with_check(None)
        .into_vec()
        .is_ok_and(|decoded| decoded.len() == 21 && decoded[0] == 0x41)
}

fn valid_utxo_address(network: &str, address: &str) -> bool {
    let expected_hrp = if network == "bitcoin" { "bc" } else { "ltc" };
    if let Ok((hrp, _version, program)) = bech32::segwit::decode(address) {
        return hrp.to_string() == expected_hrp && (program.len() == 20 || program.len() == 32);
    }
    let Ok(decoded) = bs58::decode(address).with_check(None).into_vec() else {
        return false;
    };
    if decoded.len() != 21 {
        return false;
    }
    match network {
        "bitcoin" => matches!(decoded[0], 0x00 | 0x05),
        "litecoin" => matches!(decoded[0], 0x30 | 0x32 | 0x05),
        _ => false,
    }
}

fn valid_xrp_address(address: &str) -> bool {
    bs58::decode(address)
        .with_alphabet(bs58::Alphabet::RIPPLE)
        .with_check(None)
        .into_vec()
        .is_ok_and(|decoded| decoded.len() == 21 && decoded[0] == 0x00)
}

fn valid_address(network: &str, address: &str) -> bool {
    if is_evm_network(network) {
        valid_evm_address(address)
    } else {
        match network {
            "bitcoin" | "litecoin" => valid_utxo_address(network, address),
            "solana" => valid_solana_address(address),
            "tron" => valid_tron_address(address),
            "xrp" => valid_xrp_address(address),
            _ => false,
        }
    }
}

/// Validates a network/address pair without ever handling key material.
/// EVM aliases share EIP-55 rules, Solana must decode to exactly 32 bytes,
/// and TRON must have a valid Base58Check checksum and 0x41 network prefix.
#[unsafe(no_mangle)]
pub extern "C" fn anytime_validate_address(network: *const c_char, address: *const c_char) -> bool {
    if network.is_null() || address.is_null() {
        return false;
    }
    let (network, address) = unsafe {
        let Ok(network) = CStr::from_ptr(network).to_str() else {
            return false;
        };
        let Ok(address) = CStr::from_ptr(address).to_str() else {
            return false;
        };
        (network, address)
    };
    valid_address(network, address)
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
    let debit_sum = debits.iter().map(|value| *value as u128).sum::<u128>();
    let credit_sum = credits.iter().map(|value| *value as u128).sum::<u128>();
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
        assert!(anytime_validate_balanced(
            debits.as_ptr(),
            2,
            credits.as_ptr(),
            2
        ));
        assert!(!anytime_validate_balanced(
            debits.as_ptr(),
            2,
            credits.as_ptr(),
            1
        ));
    }

    #[test]
    fn evm_addresses_enforce_checksums_and_network_aliases() {
        assert!(valid_address(
            "ethereum",
            "0x52908400098527886E0F7030069857D2E4169EE7"
        ));
        assert!(valid_address(
            "base",
            "0x52908400098527886e0f7030069857d2e4169ee7"
        ));
        assert!(!valid_address(
            "ethereum",
            "0x52908400098527886E0F7030069857D2E4169Ee7"
        ));
        assert!(!valid_address(
            "bitcoin",
            "0x52908400098527886E0F7030069857D2E4169EE7"
        ));
    }

    #[test]
    fn solana_addresses_must_decode_to_a_public_key() {
        assert!(valid_address("solana", "11111111111111111111111111111111"));
        assert!(!valid_address("solana", "1111"));
        assert!(!valid_address(
            "solana",
            "0x1111111111111111111111111111111111111111"
        ));
    }

    #[test]
    fn utxo_addresses_validate_network_checksums_and_witness_programs() {
        assert!(valid_address(
            "bitcoin",
            "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu"
        ));
        assert!(valid_address(
            "litecoin",
            "ltc1qjmxnz78nmc8nq77wuxh25n2es7rzm5c2rkk4wh"
        ));
        assert!(!valid_address(
            "litecoin",
            "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu"
        ));
        assert!(!valid_address(
            "bitcoin",
            "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyy"
        ));
        let mut legacy = vec![0x00];
        legacy.extend_from_slice(&[1u8; 20]);
        let legacy = bs58::encode(legacy).with_check().into_string();
        assert!(valid_address("bitcoin", &legacy));
        assert!(!valid_address("litecoin", &legacy));
    }

    #[test]
    fn xrp_addresses_use_the_ripple_alphabet_and_account_prefix() {
        assert!(valid_address("xrp", "rHsMGQEkVNJmpGWs8XUBoTBiAAbwxZN5v3"));
        assert!(valid_address("xrp", "rPT1Sjq2YGrBMTttX4GZHjKu9dyfzbpAYe"));
        assert!(!valid_address("xrp", "rHsMGQEkVNJmpGWs8XUBoTBiAAbwxZN5v4"));
        assert!(!valid_address("xrp", "TUEZSdKsoDHQMeZwihtdoBiN46zxhGWYdH"));
    }

    #[test]
    fn tron_addresses_require_a_valid_checksum_and_prefix() {
        let mut payload = vec![0x41];
        payload.extend_from_slice(&[7u8; 20]);
        let address = bs58::encode(&payload).with_check().into_string();
        assert!(valid_address("tron", &address));
        let mut corrupted = address.into_bytes();
        let last = corrupted.len() - 1;
        corrupted[last] = if corrupted[last] == b'1' { b'2' } else { b'1' };
        assert!(!valid_address(
            "tron",
            std::str::from_utf8(&corrupted).unwrap()
        ));
    }

    #[test]
    fn ffi_rejects_null_and_invalid_utf8_boundaries() {
        let ethereum = std::ffi::CString::new("ethereum").unwrap();
        let address = std::ffi::CString::new("0x1111111111111111111111111111111111111111").unwrap();
        assert!(anytime_validate_address(
            ethereum.as_ptr(),
            address.as_ptr()
        ));
        assert!(!anytime_validate_address(
            std::ptr::null(),
            address.as_ptr()
        ));
    }
}

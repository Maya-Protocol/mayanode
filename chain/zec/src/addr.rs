use crate::error::ZecError;
use crate::network::Network;
use bitflags::bitflags;
use tracing::{debug, info, warn}; // Import tracing macros
#[cfg(feature = "uniffi")]
use uniffi::{export, Enum};
use zcash_address::unified::Typecode;
use zcash_keys::address::Address;
use zcash_primitives::consensus::Parameters;

bitflags! {
    /// A set of flags describing the components found in a Unified Address.
    #[derive(Clone, Copy, Debug, PartialEq, Eq)]
    pub struct ComponentFlags: u8 {
        const EMPTY       = 0b0000_0000;
        const TRANSPARENT = 0b0000_0001;
        const SAPLING     = 0b0000_0010;
        const ORCHARD     = 0b0000_0100;
    }
}

/// Helper function
///
/// Inspects a Unified Address and returns a set of flags indicating which
/// component types it contains.
pub fn get_ua_components(ua: &zcash_keys::address::UnifiedAddress) -> ComponentFlags {
    let mut flags = ComponentFlags::EMPTY;

    for typecode in ua.receiver_types() {
        match typecode {
            Typecode::P2pkh | Typecode::P2sh => {
                flags |= ComponentFlags::TRANSPARENT;
            }
            Typecode::Sapling => {
                flags |= ComponentFlags::SAPLING;
            }
            Typecode::Orchard => {
                flags |= ComponentFlags::ORCHARD;
            }
            _ => (), // Ignore unknown types
        }
    }
    flags
}

// Used only in internal Rust tests
pub fn validate_address_vcur(address: String, network: Network) -> Result<(), ZecError> {
    return validate_address_v127(address, network); // feat/tex-zec-new
}

pub fn validate_address_v127(address: String, network: Network) -> Result<(), ZecError> {
    // feat/tex-zec-new
    let r: Option<Address> = Address::decode(&network, &address);
    // Match on the result of decode
    match r {
        Some(Address::Tex(_)) => {
            // accept TEX address as valid
            debug!(addr = %address, kind = "TEX", "Decoded as a valid TEX address");
            Ok(())
        }
        Some(Address::Transparent(_transparent_addr)) => {
            // transparent address types
            debug!(addr = %address, kind = "Transparent", "Decoded as a valid transparent address");
            Ok(())
        }
        Some(Address::Sapling(_)) => {
            // We now support Sapling addresses for receiving
            debug!(addr = %address, kind = "Sapling", "Decoded as a valid Sapling address");
            Ok(())
        }
        Some(Address::Unified(unified_addr)) => {
            let components = get_ua_components(&unified_addr);

            // For unified addresses, we need at least one of transparent, sapling, or orchard component
            if components.intersects(
                ComponentFlags::TRANSPARENT | ComponentFlags::SAPLING | ComponentFlags::ORCHARD,
            ) {
                Ok(())
            } else {
                Err(ZecError::GenericError(format!("Unified address without transparent, sapling, or orchard components: {address}")))
            }
        }
        None => {
            // decoding failed entirely (bad format, checksum, etc.)
            Err(ZecError::GenericError(format!(
                "Invalid address format or checksum for {network}: {address}"
            )))
        }
    }
}

pub fn validate_address_v124(address: String, network: Network) -> Result<(), ZecError> {
    let r: Option<Address> = Address::decode(&network, &address);
    // Match on the result of decode
    match r {
        Some(Address::Tex(_)) => {
            warn!(addr = %address, "Decoded as TEX address (considered invalid)");
            // treat TEX address as invalid
            Err(ZecError::GenericError(format!(
                "Invalid address type (TEX): {address}"
            )))
        }
        Some(Address::Transparent(_transparent_addr)) => {
            // transparent address types
            debug!(addr = %address, kind = "Transparent", "Decoded as a valid transparent address");
            Ok(())
        }
        Some(Address::Sapling(_)) => {
            // We now support Sapling addresses for receiving
            debug!(addr = %address, kind = "Sapling", "Decoded as a valid Sapling address");
            Ok(())
        }
        Some(Address::Unified(unified_addr)) => {
            let components = get_ua_components(&unified_addr);

            // For unified addresses, we need at least one of transparent, sapling, or orchard component
            if components.intersects(
                ComponentFlags::TRANSPARENT | ComponentFlags::SAPLING | ComponentFlags::ORCHARD,
            ) {
                Ok(())
            } else {
                Err(ZecError::GenericError(format!("Unified address without transparent, sapling, or orchard components: {address}")))
            }
        }
        None => {
            // decoding failed entirely (bad format, checksum, etc.)
            Err(ZecError::GenericError(format!(
                "Invalid address format or checksum for {network}: {address}"
            )))
        }
    }
}

pub fn validate_address_v1(address: String, network: Network) -> Result<(), ZecError> {
    // zec-shielded
    let r: Option<Address> = Address::decode(&network, &address);
    // Match on the result of decode
    match r {
        Some(Address::Tex(_)) => {
            warn!(addr = %address, "Decoded as TEX address (considered invalid)");
            // treat TEX address as invalid
            Err(ZecError::GenericError(format!(
                "Invalid address type (TEX): {}",
                address
            )))
        }
        Some(Address::Transparent(_transparent_addr)) => {
            // transparent address types
            debug!(addr = %address, kind = "Transparent", "Decoded as a valid transparent address");
            Ok(())
        }
        Some(_) => {
            debug!(addr = %address, "Decoded as valid but unsupported address");
            Err(ZecError::GenericError(format!(
                "Unsupported address type: {}",
                address
            )))
        }
        None => {
            // decoding failed entirely (bad format, checksum, etc.)
            info!(addr = %address, "Failed to decode address (invalid format/checksum)");
            Err(ZecError::GenericError(format!(
                "Invalid address format or checksum: {}",
                address
            )))
        }
    }
}

// Helper function to determine if an address is transparent
pub fn is_transparent_address_v124(address: &str, network: &Network) -> bool {
    if let Some(addr) = Address::decode(network, address) {
        match addr {
            Address::Transparent(_) => true,
            Address::Unified(ua) => ua.transparent().is_some(),
            _ => false,
        }
    } else {
        false
    }
}

// Helper function to check if an address is transparent or has a transparent component
// Returns Ok(true) for:
// - Transparent addresses (t1, t3, tm)
// - TEX addresses
// - Unified addresses with transparent component
// Returns Ok(false) for:
// - Sapling-only addresses
// - Unified addresses without transparent component
// - Orchard-only addresses
// Returns Err for:
// - Invalid addresses
pub fn is_or_has_transparent_v127(address: &str, network: &Network) -> Result<bool, ZecError> {
    // feat/tex-zec-new
    if let Some(addr) = Address::decode(network, address) {
        let has_transparent = match addr {
            Address::Tex(_) | Address::Transparent(_) => true,
            Address::Unified(ua) => ua.transparent().is_some(),
            _ => false,
        };
        Ok(has_transparent)
    } else {
        Err(ZecError::InvalidAddress(format!(
            "Invalid address format or checksum for {:?}",
            network
        )))
    }
}

// Helper function to check if an address is transparent or has a transparent component
// Returns Ok(true) for:
// - Transparent addresses (t1, t3, tm)
// - Unified addresses with transparent component
// Returns Ok(false) for:
// - Sapling-only addresses
// - Unified addresses without transparent component
// - Orchard-only addresses
// Returns Err for:
// - Invalid addresses
pub fn is_or_has_transparent_v125(address: &str, network: &Network) -> Result<bool, ZecError> {
    if let Some(addr) = Address::decode(network, address) {
        let has_transparent = match addr {
            Address::Transparent(_) => true,
            Address::Unified(ua) => ua.transparent().is_some(),
            _ => false,
        };
        Ok(has_transparent)
    } else {
        Err(ZecError::InvalidAddress(format!(
            "Invalid address format or checksum for {:?}",
            network
        )))
    }
}

// Helper function to validate that we can receive transactions from shielded addresses
pub fn validate_shielded_source(address: &str, network: &Network) -> Result<(), ZecError> {
    if let Some(addr) = Address::decode(network, address) {
        match addr {
            // Any shielded address can send to our transparent addresses
            Address::Sapling(_) => Ok(()),
            Address::Unified(unified_addr) => {
                let components = get_ua_components(&unified_addr);

                // Unified addresses must have either Sapling or Orchard components
                if components.intersects(ComponentFlags::SAPLING | ComponentFlags::ORCHARD) {
                    Ok(())
                } else {
                    Err(ZecError::GenericError(format!(
                        "Unified address without Sapling or Orchard component: {address}"
                    )))
                }
            }
            _ => Err(ZecError::GenericError(format!(
                "Address is not a supported shielded type: {address}"
            ))),
        }
    } else {
        Err(ZecError::InvalidAddress(address.to_string()))
    }
}

pub fn tex_to_transparent_address(address: &str) -> Option<String> {
    let networks = [Network::Main, Network::Test, Network::Regtest];
    for network in networks {
        if let Some(Address::Tex(bytes)) = Address::decode(&network, address) {
            if let Some(transparent) = Address::Tex(bytes).to_transparent_address() {
                let normalized = Address::Transparent(transparent)
                    .to_zcash_address(&network)
                    .to_string();
                return Some(normalized);
            }
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    const TEX_BYTES: [u8; 20] = [
        0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc, 0xfe, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd,
        0xef, 0x11, 0x33, 0x55, 0x77,
    ];
    const TEX_MAIN_BECH32: &str = "tex1s2rt77ggv6q989lr49rkgzmh5slsksa9khdgte";
    const TEX_TEST_BECH32: &str = "textest1qyqszqgpqyqszqgpqyqszqgpqyqszqgpfcjgfy";

    fn tex_string(network: Network) -> String {
        let addr = Address::Tex(TEX_BYTES);
        addr.to_zcash_address(&network).to_string()
    }

    #[test]
    fn tex_addresses_are_supported_in_v127() {
        // feat/tex-zec-new
        let network_main = Network::Main;
        let network_test = Network::Test;

        let main_tex = tex_string(network_main);
        assert!(validate_address_v127(main_tex.clone(), network_main).is_ok());
        assert!(is_or_has_transparent_v127(&main_tex, &network_main)
            .expect("mainnet TEX address should decode"));

        let test_tex = tex_string(network_test);
        assert!(validate_address_v127(test_tex.clone(), network_test).is_ok());
        assert!(is_or_has_transparent_v127(&test_tex, &network_test)
            .expect("testnet TEX address should decode"));
    }

    // TODO: Remove on hardfork
    #[test]
    fn tex_addresses_fail_legacy_validators() {
        let network = Network::Main;
        let tex_addr = tex_string(network);

        assert!(
            validate_address_v124(tex_addr.clone(), network).is_err(),
            "v1.24 validator must continue rejecting TEX addresses"
        );
        assert!(
            validate_address_v1(tex_addr.clone(), network).is_err(),
            "v1 validator must continue rejecting TEX addresses"
        );
        assert!(
            !is_transparent_address_v124(&tex_addr, &network),
            "legacy transparent helper must continue treating TEX as non-transparent"
        );
    }

    #[test]
    fn tex_bech32_strings_round_trip() {
        let decoded_main =
            Address::decode(&Network::Main, TEX_MAIN_BECH32).expect("mainnet TEX string decodes");
        let main_bytes = match decoded_main {
            Address::Tex(bytes) => bytes,
            other => panic!("unexpected variant for mainnet TEX string: {other:?}"),
        };
        assert_eq!(
            Address::Tex(main_bytes)
                .to_zcash_address(&Network::Main)
                .to_string(),
            TEX_MAIN_BECH32
        );

        let decoded_test =
            Address::decode(&Network::Test, TEX_TEST_BECH32).expect("testnet TEX string decodes");
        let test_bytes = match decoded_test {
            Address::Tex(bytes) => bytes,
            other => panic!("unexpected variant for testnet TEX string: {other:?}"),
        };
        assert_eq!(
            Address::Tex(test_bytes)
                .to_zcash_address(&Network::Test)
                .to_string(),
            TEX_TEST_BECH32
        );
    }

    #[test]
    fn tex_addresses_normalize_to_transparent() {
        let tex_addr = tex_string(Network::Regtest);
        let normalized =
            super::tex_to_transparent_address(&tex_addr).expect("tex address should normalize");
        assert!(
            normalized.starts_with("tm"),
            "normalized address should be regtest transparent, got {normalized}"
        );

        let transparent = normalized.clone();
        assert!(
            super::tex_to_transparent_address(&transparent).is_none(),
            "transparent addresses should not re-normalize"
        );
    }
}

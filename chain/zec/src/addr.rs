use crate::error::ZecError;
use crate::network::Network;
use bitflags::bitflags;
use tracing::{debug, info, warn}; // Import tracing macros
#[cfg(feature = "uniffi")]
use uniffi::{export, Enum};
use zcash_address::unified::Typecode;
use zcash_keys::address::{Address, UnifiedAddress};
use zcash_keys::encoding::AddressCodec;
use crate::keys::derive_unified_address_components;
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
            Address::Tex(_) => {
                return Err(ZecError::InvalidAddress(format!(
                    "Invalid address type (TEX) for {:?}",
                    network
                )))
            }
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

/// Normalize a Zcash address to the exact receiver kind the transaction builder will use
/// for outbounds, returning the canonical address string for that receiver on the given
/// network.
///
/// Selection logic mirrors build_unauthorized_tx/build_ptx:
/// - TEX or Transparent: convert/use the transparent receiver
/// - Unified:
///   - with shielded feature: prefer Orchard, then Sapling, then Transparent
///   - without shielded: use Transparent only (error if shielded-only UA)
/// - Sapling/Orchard:
///   - with shielded feature: return as-is
///   - without shielded: error (not supported in production)
pub fn normalize_address_for_outbound(address: String, network: Network) -> Result<String, ZecError> {
    let decoded: Option<Address> = Address::decode(&network, &address);
    let addr = match decoded {
        Some(a) => a,
        None => return Err(ZecError::InvalidAddress(address)),
    };

    match addr {
        Address::Tex(_) | Address::Transparent(_) => {
            let t = addr
                .to_transparent_address()
                .ok_or_else(|| ZecError::GenericError("TEX/transparent address missing payload".into()))?;
            Ok(Address::Transparent(t).to_zcash_address(&network).to_string())
        }
        // Return canonical Sapling address string
        Address::Sapling(s) => Ok(s.encode(&network)),
        Address::Unified(u) => {
            // Use the existing helper to construct canonical receiver strings
            let comps = derive_unified_address_components(u.encode(&network), network)?;
            if let Some(o) = comps.orchard {
                return Ok(o);
            }
            if let Some(s) = comps.sapling {
                return Ok(s);
            }
            if let Some(t) = comps.transparent {
                return Ok(t);
            }
            Err(ZecError::GenericError("Unified address has no usable receiver".into()))
        }
    }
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
    fn normalize_for_outbound_tex_to_transparent() {
        let tex_addr = tex_string(Network::Regtest);
        let norm = normalize_address_for_outbound(tex_addr.clone(), Network::Regtest)
            .expect("normalize tex");
        assert!(norm.starts_with("tm"), "expected regtest transparent, got {norm}");
    }

    #[test]
    fn normalize_for_outbound_unified_prefers_orchard_or_transparent() {
        // UA with orchard+sapling+transparent from Go tests
        let ua = "uregtest177ng78krqe8mz8qhme9lj6jndp58m6z459ve4w08gekk5098y4yeskaghjgt9ruz6da60875z0hr4k8cftdszhqgxyzwmuse9rqn2f540rnch6ud93lzt5nqv74evamnry726exlyle7wfjwy3ucf4t0tz85vgrpv276sjh5lj7r79qjjd7a8fxrh3s2cpejj8l2m26mr3v7xdy2e04".to_string();
        let norm = normalize_address_for_outbound(ua, Network::Regtest);
        assert!(norm.is_ok());
        let v = norm.unwrap();
        assert!(v.starts_with("uregtest1"), "expected orchard-only UA, got {v}");
    }

    #[test]
    fn normalize_for_outbound_unified_sapling_only() {
        // UA with sapling-only
        let ua = "uregtest1yza8lfdp5l0gfek92x8kjztdg2a385re8kvx80apfwy6ymy77xjx2gwf0f8llgpdmhrk4tvkzw6du9mmz6lvrufaw0r6f66wys5grjq0".to_string();
        let norm = normalize_address_for_outbound(ua, Network::Regtest);
        assert!(norm.is_ok());
        let v = norm.unwrap();
        assert!(v.starts_with("zregtestsapling1"), "expected sapling address, got {v}");
    }
}

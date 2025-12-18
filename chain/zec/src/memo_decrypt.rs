use crate::error::ZecError;
use crate::network::Network;

use orchard::{
    keys::{
        IncomingViewingKey as OrchardIncomingViewingKey, OutgoingViewingKey as OrchardOutgoingViewingKey,
    },
    note_encryption::OrchardDomain,
};
use sapling::{
    keys::OutgoingViewingKey as SaplingOutgoingViewingKey,
    note_encryption::{try_sapling_note_decryption, try_sapling_output_recovery, Zip212Enforcement},
    zip32::IncomingViewingKey,
};
use serde::{Deserialize, Serialize};
use std::io::Cursor;
use zcash_keys::address::Receiver as UnifiedReceiver;
use zcash_keys::encoding::AddressCodec;
use zcash_note_encryption::{try_note_decryption, try_output_recovery_with_ovk};
use zcash_primitives::transaction::Transaction;
use zcash_protocol::{
    consensus::{BlockHeight, BranchId as ZcashBranchId, Parameters},
    memo::{Memo, MemoBytes},
};

#[derive(Clone, Copy, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub enum ShieldedPool {
    Sapling,
    Orchard,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct DecryptedShieldedOutput {
    pub pool: ShieldedPool,
    pub address: String,
    pub amount: u64,
    pub memo: String,
}

/// Attempts to decrypt a Sapling shielded output and extract the memo.
///
/// # Arguments
/// * `output_bytes` - The raw bytes of a Sapling OutputDescription
/// * `ivk_bytes` - The Incoming Viewing Key bytes (32 bytes)
/// * `tx_bytes` - Full transaction bytes (needed for branch ID)
/// * `mined_height` - Block height where transaction was mined
/// * `network` - Network (Mainnet/Testnet)
///
/// # Returns
/// * `Ok(Some(Vec<u8>))` - Successfully decrypted memo bytes (up to 512 bytes)
/// * `Ok(None)` - Output could not be decrypted with this IVK (not ours)
/// * `Err` - Parsing or decryption error
pub fn try_decrypt_sapling_memo(
    tx_bytes: Vec<u8>,
    ivk_bytes: Vec<u8>,
    mined_height: u32,
    network: Network,
) -> Result<Option<Vec<u8>>, ZecError> {
    // Parse IVK from bytes - Sapling IVK is 64 bytes (diversifier key || scalar)
    if ivk_bytes.len() != 64 {
        return Err(ZecError::GenericError(format!(
            "Invalid Sapling IVK length: expected 64 bytes, got {}",
            ivk_bytes.len()
        )));
    }

    let mut ivk_arr = [0u8; 64];
    ivk_arr.copy_from_slice(&ivk_bytes);

    let ivk = IncomingViewingKey::from_bytes(&ivk_arr)
        .into_option()
        .ok_or_else(|| ZecError::GenericError("Invalid IVK bytes".into()))?;
    let pivk = ivk.prepare();

    // Determine branch ID from height
    let height = BlockHeight::from_u32(mined_height);
    let branch_id = ZcashBranchId::for_height(&network, height);

    // Parse transaction
    let mut cur = Cursor::new(&tx_bytes[..]);
    let tx = Transaction::read(&mut cur, branch_id)
        .map_err(|e| ZecError::GenericError(format!("Failed to parse transaction: {e}")))?;

    // Get Sapling bundle
    let sapling_bundle = match tx.sapling_bundle() {
        Some(bundle) => bundle,
        None => return Ok(None), // No Sapling outputs in this tx
    };

    let zip212 = Zip212Enforcement::On;

    // Try to decrypt each output
    for output in sapling_bundle.shielded_outputs() {
        if let Some((_note, _addr, memo)) = try_sapling_note_decryption(&pivk, output, zip212) {
            // Successfully decrypted - extract memo
            // Memo is a [u8; 512] array, convert to Vec<u8>
            let memo_slice: &[u8] = memo.as_ref();
            return Ok(Some(memo_slice.to_vec()));
        }
    }

    // None of the outputs could be decrypted with this IVK
    Ok(None)
}

/// Attempts to decrypt an Orchard shielded action and extract the memo.
///
/// # Arguments
/// * `tx_bytes` - Full transaction bytes
/// * `ivk_bytes` - The Orchard Incoming Viewing Key bytes
/// * `mined_height` - Block height where transaction was mined
/// * `network` - Network (Mainnet/Testnet)
///
/// # Returns
/// * `Ok(Some(Vec<u8>))` - Successfully decrypted memo bytes (up to 512 bytes)
/// * `Ok(None)` - Output could not be decrypted with this IVK (not ours)
/// * `Err` - Parsing or decryption error
pub fn try_decrypt_orchard_memo(
    tx_bytes: Vec<u8>,
    ivk_bytes: Vec<u8>,
    mined_height: u32,
    network: Network,
) -> Result<Option<Vec<u8>>, ZecError> {
    if ivk_bytes.len() != 64 {
        return Err(ZecError::GenericError(format!(
            "Invalid Orchard IVK length: expected 64 bytes, got {}",
            ivk_bytes.len()
        )));
    }

    let mut ivk_arr = [0u8; 64];
    ivk_arr.copy_from_slice(&ivk_bytes);

    let ivk = OrchardIncomingViewingKey::from_bytes(&ivk_arr)
        .into_option()
        .ok_or_else(|| ZecError::GenericError("Invalid Orchard IVK bytes".into()))?;
    let pivk = ivk.prepare();

    let height = BlockHeight::from_u32(mined_height);
    let branch_id = ZcashBranchId::for_height(&network, height);

    let mut cur = Cursor::new(&tx_bytes[..]);
    let tx = Transaction::read(&mut cur, branch_id)
        .map_err(|e| ZecError::GenericError(format!("Failed to parse transaction: {e}")))?;

    let bundle = match tx.orchard_bundle() {
        Some(bundle) => bundle,
        None => return Ok(None),
    };

    for action in bundle.actions() {
        let domain = OrchardDomain::for_action(action);
        if let Some((_note, _addr, memo)) = try_note_decryption(&domain, &pivk, action) {
            return Ok(Some(memo.to_vec()));
        }
    }

    Ok(None)
}

/// Attempts to decrypt every Sapling/Orchard output in `tx_bytes` using zero OVK.
///
/// Returns all successfully recovered notes, including their pool, amount, address, and memo text.
pub fn decrypt_shielded_outputs(
    tx_bytes: Vec<u8>,
    network: Network,
    mined_height: u32,
) -> Result<Vec<DecryptedShieldedOutput>, ZecError> {
    let height = BlockHeight::from_u32(mined_height);
    let branch_id = ZcashBranchId::for_height(&network, height);

    let mut cursor = Cursor::new(&tx_bytes[..]);
    let tx = Transaction::read(&mut cursor, branch_id)
        .map_err(|e| ZecError::GenericError(format!("Failed to parse transaction: {e}")))?;

    let zero_ovk = [0u8; 32];
    let sapling_ovk = SaplingOutgoingViewingKey(zero_ovk);
    let orchard_ovk = OrchardOutgoingViewingKey::from(zero_ovk);
    let mut decrypted = Vec::new();

    if let Some(bundle) = tx.sapling_bundle() {
        for output in bundle.shielded_outputs() {
            if let Some((note, address, memo_bytes)) =
                try_sapling_output_recovery(&sapling_ovk, output, Zip212Enforcement::On)
            {
                decrypted.push(DecryptedShieldedOutput {
                    pool: ShieldedPool::Sapling,
                    address: address.encode(&network),
                    amount: note.value().inner(),
                    memo: memo_bytes_to_string(&memo_bytes)?,
                });
            }
        }
    }

    if let Some(bundle) = tx.orchard_bundle() {
        for action in bundle.actions() {
            let domain = OrchardDomain::for_action(action);
            if let Some((note, address, memo_bytes)) = try_output_recovery_with_ovk(
                &domain,
                &orchard_ovk,
                action,
                action.cv_net(),
                &action.encrypted_note().out_ciphertext,
            ) {
                decrypted.push(DecryptedShieldedOutput {
                    pool: ShieldedPool::Orchard,
                    address: encode_orchard_address(address, network),
                    amount: note.value().inner(),
                    memo: memo_bytes_to_string(&memo_bytes)?,
                });
            }
        }
    }

    Ok(decrypted)
}

fn memo_bytes_to_string(raw: &[u8; 512]) -> Result<String, ZecError> {
    let memo_bytes =
        MemoBytes::from_bytes(raw).map_err(|e| ZecError::GenericError(format!("invalid memo: {e}")))?;
    match Memo::try_from(&memo_bytes) {
        Ok(Memo::Empty) => Ok(String::new()),
        Ok(Memo::Text(text)) => {
            let s: String = text.into();
            Ok(s)
        }
        Ok(Memo::Arbitrary(bytes)) => Ok(format!("0x{}", hex::encode(bytes.as_ref()))),
        Ok(Memo::Future(_)) => Ok(format!("0x{}", hex::encode(memo_bytes.as_slice()))),
        Err(e) => Err(ZecError::GenericError(format!("invalid memo bytes: {e}"))),
    }
}

fn encode_orchard_address(address: orchard::Address, network: Network) -> String {
    let receiver = UnifiedReceiver::Orchard(address);
    receiver
        .to_zcash_address(network.network_type())
        .to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sapling_ivk_length_validation() {
        let err = try_decrypt_sapling_memo(vec![], vec![0u8; 63], 0, Network::Regtest).unwrap_err();
        assert!(
            err.to_string().contains("Invalid Sapling IVK length"),
            "unexpected error for short IVK: {err:?}"
        );

        let err = try_decrypt_sapling_memo(vec![], vec![0u8; 65], 0, Network::Regtest).unwrap_err();
        assert!(
            err.to_string().contains("Invalid Sapling IVK length"),
            "unexpected error for long IVK: {err:?}"
        );
    }

    #[test]
    fn sapling_ivk_rejects_non_canonical_field_elements() {
        let mut ivk = [0u8; 64];
        ivk.fill(0xFF); // Non-canonical field element

        let err = try_decrypt_sapling_memo(vec![], ivk.to_vec(), 0, Network::Regtest).unwrap_err();
        assert!(
            err.to_string().contains("Invalid IVK bytes"),
            "expected invalid bytes error, got {err:?}"
        );
    }

    #[test]
    fn orchard_ivk_length_validation() {
        let err = try_decrypt_orchard_memo(vec![], vec![0u8; 63], 0, Network::Regtest).unwrap_err();
        assert!(
            err.to_string().contains("Invalid Orchard IVK length"),
            "unexpected error for short IVK: {err:?}"
        );

        let err = try_decrypt_orchard_memo(vec![], vec![0u8; 65], 0, Network::Regtest).unwrap_err();
        assert!(
            err.to_string().contains("Invalid Orchard IVK length"),
            "unexpected error for long IVK: {err:?}"
        );
    }

    #[test]
    fn orchard_ivk_rejects_zero_scalar() {
        let ivk = [0u8; 64];
        // The Orchard IVK portion must be non-zero; leave diversifier key zero,
        // and use zero scalar which NonZeroPallasBase should reject.
        let err = try_decrypt_orchard_memo(vec![], ivk.to_vec(), 0, Network::Regtest).unwrap_err();
        assert!(
            err.to_string().contains("Invalid Orchard IVK bytes"),
            "expected invalid bytes error, got {err:?}"
        );
    }
}

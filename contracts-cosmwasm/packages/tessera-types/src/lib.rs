//! Types shared by the Tessera CosmWasm contracts and checked against the
//! cross-language vectors in `test-vectors/messages.json`.
//!
//! * [`message`]: message format and ID (SPEC.md §4).
//! * [`commitment`]: commitment storage locations (SPEC.md §5).
//! * [`tusdc`]: the tUSDC transfer payload (SPEC.md §8.2).
//! * [`rate_limit`], [`ownership`]: safety rails (SPEC.md §8.3, §10).
//! * [`interfaces`]: messages exchanged between contracts.

pub mod commitment;
pub mod interfaces;
pub mod message;
pub mod ownership;
pub mod rate_limit;
pub mod tusdc;

use sha3::{Digest, Keccak256};

/// Keccak-256 as used by Ethereum.
pub fn keccak256(data: &[u8]) -> [u8; 32] {
    Keccak256::digest(data).into()
}

/// Copies a slice into a fixed 32-byte array, or `None` if the length differs.
pub fn bytes32(b: &[u8]) -> Option<[u8; 32]> {
    b.try_into().ok()
}

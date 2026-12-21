//! Commitment storage locations (SPEC.md §5).

use crate::keccak256;

/// ERC-7201 base of the Sepolia Outbox namespace `tessera.storage.Outbox`.
pub const SEPOLIA_OUTBOX_STORAGE_BASE: [u8; 32] = [
    0x4b, 0x64, 0xee, 0x5f, 0xb9, 0x16, 0x16, 0xde, 0x71, 0x3c, 0x69, 0x29, 0x12, 0x32, 0x57, 0x1d,
    0xc4, 0x9e, 0x68, 0xe7, 0x81, 0xe8, 0xe6, 0x92, 0x6d, 0x50, 0xf6, 0x9c, 0x03, 0x0d, 0x53, 0x00,
];

/// Prefix of raw commitment keys in the Neutron outbox store. cw-storage-plus
/// keys start with 0x00 (map namespace length) or a printable item name.
pub const NEUTRON_COMMITMENT_PREFIX: u8 = 0x01;

/// Value stored for every commitment on Neutron.
pub const COMMITMENT_VALUE: &[u8] = &[0x01];

/// Sepolia Outbox storage slot of `commitments[id]`: keccak256(abi.encode(id, base)).
pub fn sepolia_slot(id: &[u8; 32]) -> [u8; 32] {
    let mut pre = [0u8; 64];
    pre[..32].copy_from_slice(id);
    pre[32..].copy_from_slice(&SEPOLIA_OUTBOX_STORAGE_BASE);
    keccak256(&pre)
}

/// Key of `commitments[id]` in the Sepolia Outbox's storage trie.
pub fn sepolia_storage_trie_key(id: &[u8; 32]) -> [u8; 32] {
    keccak256(&sepolia_slot(id))
}

/// Raw key written by the Neutron outbox: 0x01 ‖ id.
pub fn neutron_store_key(id: &[u8; 32]) -> [u8; 33] {
    let mut k = [0u8; 33];
    k[0] = NEUTRON_COMMITMENT_PREFIX;
    k[1..].copy_from_slice(id);
    k
}

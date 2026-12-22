//! The SSZ hashing the light client needs (consensus-specs `ssz/simple-serialize.md`,
//! `phase0/beacon-chain.md`): SHA-256 Merkle roots, Merkle branches, signing roots.

use sha2::{Digest, Sha256};

pub type Root = [u8; 32];

pub const SYNC_COMMITTEE_SIZE: usize = 512;
pub const PUBKEY_LEN: usize = 48;

pub fn hash_pair(a: &[u8], b: &[u8]) -> Root {
    let mut h = Sha256::new();
    h.update(a);
    h.update(b);
    h.finalize().into()
}

/// Merkle root of a power-of-two number of chunks.
pub fn merkleize(chunks: &[Root]) -> Option<Root> {
    if chunks.is_empty() || !chunks.len().is_power_of_two() {
        return None;
    }
    let mut layer = chunks.to_vec();
    while layer.len() > 1 {
        layer = layer
            .chunks_exact(2)
            .map(|p| match p {
                [l, r] => hash_pair(l, r),
                _ => [0; 32],
            })
            .collect();
    }
    layer.first().copied()
}

fn uint64_chunk(v: u64) -> Root {
    let mut c = [0u8; 32];
    if let Some(head) = c.get_mut(..8) {
        head.copy_from_slice(&v.to_le_bytes());
    }
    c
}

/// `hash_tree_root(BeaconBlockHeader)`: five fields padded to eight chunks.
pub fn beacon_header_root(
    slot: u64,
    proposer_index: u64,
    parent_root: &Root,
    state_root: &Root,
    body_root: &Root,
) -> Root {
    let chunks = [
        uint64_chunk(slot),
        uint64_chunk(proposer_index),
        *parent_root,
        *state_root,
        *body_root,
        [0; 32],
        [0; 32],
        [0; 32],
    ];
    merkleize(&chunks).unwrap_or([0; 32])
}

/// `hash_tree_root(BLSPubkey)`: 48 bytes packed into two chunks.
fn pubkey_root(pk: &[u8]) -> Root {
    let mut second = [0u8; 32];
    if let (Some(dst), Some(src)) = (second.get_mut(..16), pk.get(32..48)) {
        dst.copy_from_slice(src);
    }
    hash_pair(pk.get(..32).unwrap_or(&[0; 32]), &second)
}

/// `hash_tree_root(SyncCommittee)` from the 512 concatenated public keys and the
/// aggregate public key. Returns `None` for wrong lengths.
pub fn sync_committee_root(pubkeys: &[u8], aggregate: &[u8]) -> Option<Root> {
    if pubkeys.len() != SYNC_COMMITTEE_SIZE.checked_mul(PUBKEY_LEN)?
        || aggregate.len() != PUBKEY_LEN
    {
        return None;
    }
    let leaves: Vec<Root> = pubkeys.chunks_exact(PUBKEY_LEN).map(pubkey_root).collect();
    Some(hash_pair(&merkleize(&leaves)?, &pubkey_root(aggregate)))
}

/// `is_valid_merkle_branch` for a generalized index: the branch length must equal
/// the depth `floor(log2(gindex))`.
pub fn is_valid_branch(leaf: &Root, branch: &[Root], gindex: u64, root: &Root) -> bool {
    let Some(depth) = gindex.checked_ilog2() else {
        return false;
    };
    if usize::try_from(depth).ok() != Some(branch.len()) {
        return false;
    }
    let mut value = *leaf;
    let mut index = gindex;
    for node in branch {
        value = if index & 1 == 1 {
            hash_pair(node, &value)
        } else {
            hash_pair(&value, node)
        };
        index >>= 1;
    }
    value == *root
}

/// `compute_domain(domain_type, fork_version, genesis_validators_root)`.
pub fn compute_domain(domain_type: [u8; 4], fork_version: [u8; 4], gvr: &Root) -> Root {
    let mut version = [0u8; 32];
    if let Some(dst) = version.get_mut(..4) {
        dst.copy_from_slice(&fork_version);
    }
    let fork_data_root = hash_pair(&version, gvr);
    let mut domain = [0u8; 32];
    for (d, s) in domain
        .iter_mut()
        .zip(domain_type.iter().chain(fork_data_root.iter()))
    {
        *d = *s;
    }
    domain
}

/// `compute_signing_root(object_root, domain)` = `hash_tree_root(SigningData)`.
pub fn signing_root(object_root: &Root, domain: &Root) -> Root {
    hash_pair(object_root, domain)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn branch_rejects_wrong_length_and_tampering() {
        let leaf = [1u8; 32];
        let sib = [2u8; 32];
        // gindex 3: leaf is the right child of the root.
        let root = hash_pair(&sib, &leaf);
        assert!(is_valid_branch(&leaf, &[sib], 3, &root));
        assert!(!is_valid_branch(&leaf, &[sib], 2, &root));
        assert!(!is_valid_branch(&leaf, &[sib, sib], 3, &root));
        assert!(!is_valid_branch(&leaf, &[], 3, &root));
        assert!(!is_valid_branch(&leaf, &[sib], 0, &root));
    }

    /// Builds every branch of deterministic pseudo-random trees of depth 1..=11 (the
    /// deepest branch the client checks) and checks that each verifies only at its own
    /// generalized index and only untampered.
    #[test]
    #[allow(clippy::arithmetic_side_effects, clippy::indexing_slicing)]
    fn every_branch_of_random_trees_verifies_exactly() {
        let mut seed = [0u8; 32];
        let mut next = || {
            seed = hash_pair(&seed, b"tessera-ssz-property");
            seed
        };
        for depth in 1u32..=11 {
            let n = 1usize << depth;
            let leaves: Vec<Root> = (0..n).map(|_| next()).collect();
            let mut layers = vec![leaves.clone()];
            while layers.last().map_or(0, Vec::len) > 1 {
                let up = layers
                    .last()
                    .unwrap_or(&Vec::new())
                    .chunks_exact(2)
                    .map(|p| hash_pair(&p[0], &p[1]))
                    .collect();
                layers.push(up);
            }
            let root = merkleize(&leaves).unwrap_or_default();
            assert_eq!(layers.last().map(|l| l[0]), Some(root));
            // Every leaf for small trees, a sample of 64 for large ones.
            let step = (n / 64).max(1);
            for i in (0..n).step_by(step) {
                let branch: Vec<Root> = (0..depth as usize)
                    .map(|d| layers[d][(i >> d) ^ 1])
                    .collect();
                let gindex = (n + i) as u64;
                assert!(is_valid_branch(&leaves[i], &branch, gindex, &root));
                assert!(!is_valid_branch(&leaves[i], &branch, gindex ^ 1, &root));
                let mut bad = branch.clone();
                let k = i % bad.len();
                bad[k][i % 32] ^= 1;
                assert!(!is_valid_branch(&leaves[i], &bad, gindex, &root));
                let mut leaf = leaves[i];
                leaf[0] ^= 0x80;
                assert!(!is_valid_branch(&leaf, &branch, gindex, &root));
            }
        }
    }

    #[test]
    fn merkleize_needs_power_of_two() {
        assert_eq!(merkleize(&[]), None);
        assert_eq!(merkleize(&[[0; 32]; 3]), None);
        assert_eq!(merkleize(&[[7; 32]]), Some([7; 32]));
    }

    #[test]
    fn committee_root_checks_lengths() {
        assert_eq!(sync_committee_root(&[0; 48], &[0; 48]), None);
        assert_eq!(sync_committee_root(&[0; 512 * 48], &[0; 47]), None);
        assert!(sync_committee_root(&[0; 512 * 48], &[0; 48]).is_some());
    }
}

//! Ethereum Merkle-Patricia trie existence proofs (SPEC.md §7.2), for the
//! account and storage proofs returned by `eth_getProof`.
//!
//! The verifier walks the proof from the root, checking that each node hashes
//! to the reference held by its parent. Nodes whose encoding is shorter than
//! 32 bytes are embedded in their parent and compared by value. It rejects a
//! proof that diverges from the key, ends early, or contains extra nodes. A
//! proof of absence is always an error: callers only ever need existence.

pub mod rlp;

use sha3::{Digest, Keccak256};
use thiserror::Error;

#[derive(Error, Debug, PartialEq, Eq)]
pub enum Error {
    #[error("rlp: {0}")]
    Rlp(&'static str),
    #[error("proof node {0} does not match its reference")]
    HashMismatch(usize),
    #[error("key is not in the trie")]
    NotFound,
    #[error("malformed trie node: {0}")]
    BadNode(&'static str),
    #[error("proof is missing nodes")]
    Incomplete,
    #[error("proof has unused nodes")]
    ExtraNodes,
    #[error("malformed account")]
    BadAccount,
}

pub fn keccak256(data: &[u8]) -> [u8; 32] {
    Keccak256::digest(data).into()
}

enum Ref<'a> {
    Hash([u8; 32]),
    Inline(&'a [u8]),
}

fn child_ref<'a>(item: &rlp::Item<'a>) -> Result<Option<Ref<'a>>, Error> {
    match item {
        rlp::Item::Bytes { data: [], .. } => Ok(None),
        rlp::Item::Bytes { data, .. } => {
            let h: [u8; 32] = (*data)
                .try_into()
                .map_err(|_| Error::BadNode("child reference"))?;
            Ok(Some(Ref::Hash(h)))
        }
        rlp::Item::List { raw, .. } => {
            if raw.len() >= 32 {
                return Err(Error::BadNode("embedded node of 32 bytes or more"));
            }
            Ok(Some(Ref::Inline(raw)))
        }
    }
}

fn nibbles(key: &[u8]) -> Vec<u8> {
    key.iter().flat_map(|b| [b >> 4, b & 0x0f]).collect()
}

/// Decodes a hex-prefix path: returns (is_leaf, nibbles).
fn hex_prefix(path: &[u8]) -> Result<(bool, Vec<u8>), Error> {
    let &first = path.first().ok_or(Error::BadNode("empty path"))?;
    let flag = first >> 4;
    let is_leaf = flag >= 2;
    let odd = flag & 1 == 1;
    if flag > 3 || (!odd && first & 0x0f != 0) {
        return Err(Error::BadNode("hex-prefix flag"));
    }
    let mut out = Vec::with_capacity(path.len().saturating_mul(2));
    if odd {
        out.push(first & 0x0f);
    }
    out.extend(nibbles(path.get(1..).unwrap_or_default()));
    Ok((is_leaf, out))
}

/// Returns the value stored at `key` under `root`, as the raw bytes held in
/// the leaf (for storage this is the RLP of the slot value).
pub fn verify_proof(root: &[u8; 32], key: &[u8], proof: &[Vec<u8>]) -> Result<Vec<u8>, Error> {
    let path = nibbles(key);
    let mut pos = 0usize;
    let mut next_proof = 0usize;
    let mut reference = Ref::Hash(*root);
    loop {
        let node: &[u8] = match reference {
            Ref::Hash(h) => {
                let n = proof.get(next_proof).ok_or(Error::Incomplete)?;
                if keccak256(n) != h {
                    return Err(Error::HashMismatch(next_proof));
                }
                next_proof = next_proof.saturating_add(1);
                n
            }
            Ref::Inline(raw) => raw,
        };
        let items = rlp::decode(node)?.list()?;
        match items.len() {
            17 => {
                let &nib = path.get(pos).ok_or(Error::BadNode("value in branch"))?;
                let child = items
                    .get(usize::from(nib))
                    .ok_or(Error::BadNode("branch"))?;
                pos = pos.saturating_add(1);
                reference = child_ref(child)?.ok_or(Error::NotFound)?;
            }
            2 => {
                let (is_leaf, seg) =
                    hex_prefix(items.first().ok_or(Error::BadNode("path"))?.bytes()?)?;
                let end = pos.checked_add(seg.len()).ok_or(Error::BadNode("path"))?;
                if path.get(pos..end) != Some(seg.as_slice()) {
                    return Err(Error::NotFound);
                }
                pos = end;
                let second = items.get(1).ok_or(Error::BadNode("node"))?;
                if is_leaf {
                    if pos != path.len() {
                        return Err(Error::NotFound);
                    }
                    if next_proof != proof.len() {
                        return Err(Error::ExtraNodes);
                    }
                    let value = second.bytes()?;
                    if value.is_empty() {
                        return Err(Error::NotFound);
                    }
                    return Ok(value.to_vec());
                }
                reference = child_ref(second)?.ok_or(Error::BadNode("empty extension"))?;
            }
            _ => return Err(Error::BadNode("node arity")),
        }
    }
}

/// Proves an account under a state root and returns its storage root.
pub fn verify_account_storage_root(
    state_root: &[u8; 32],
    address: &[u8; 20],
    proof: &[Vec<u8>],
) -> Result<[u8; 32], Error> {
    let encoded = verify_proof(state_root, &keccak256(address), proof)?;
    let account = rlp::decode(&encoded)?.list()?;
    if account.len() != 4 {
        return Err(Error::BadAccount);
    }
    account
        .get(2)
        .ok_or(Error::BadAccount)?
        .bytes()?
        .try_into()
        .map_err(|_| Error::BadAccount)
}

/// Proves a storage slot under a storage root and returns the slot value's
/// RLP payload (big-endian, no leading zeros).
pub fn verify_storage(
    storage_root: &[u8; 32],
    slot: &[u8; 32],
    proof: &[Vec<u8>],
) -> Result<Vec<u8>, Error> {
    let encoded = verify_proof(storage_root, &keccak256(slot), proof)?;
    Ok(rlp::decode(&encoded)?.bytes()?.to_vec())
}

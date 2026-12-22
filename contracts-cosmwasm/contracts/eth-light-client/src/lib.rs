//! Ethereum sync-committee light client for Neutron (SPEC.md §7.1). It follows
//! consensus-specs `sync-protocol.md` for Gloas, finalized updates only: the
//! sync-committee BLS signature is verified with the CosmWasm BLS12-381 host
//! functions, and finalized execution block hashes are turned into state roots
//! by proving the RLP header that hashes to them.

pub mod contract;
pub mod msg;
pub mod ssz;

pub use contract::{execute, instantiate, query};

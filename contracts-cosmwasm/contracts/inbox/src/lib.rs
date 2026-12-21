//! Neutron inbox (SPEC.md §7.2): executes Sepolia → Neutron messages whose
//! commitment is proven with Merkle-Patricia account and storage proofs
//! against a state root finalized by the Ethereum light client.

pub mod contract;
pub mod msg;

pub use contract::{execute, instantiate, query};

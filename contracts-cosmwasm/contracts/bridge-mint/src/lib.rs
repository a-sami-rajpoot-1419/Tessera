//! Neutron side of the tUSDC bridge (SPEC.md §8): mints the Token Factory
//! denom `factory/<this>/tusdc` for proven Sepolia locks, and burns it to send
//! tUSDC back to Sepolia. It is the denom's only minter and burner.

pub mod contract;
pub mod msg;
pub mod tokenfactory;

pub use contract::{execute, instantiate, query};

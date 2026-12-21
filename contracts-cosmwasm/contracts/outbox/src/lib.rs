//! Neutron outbox (SPEC.md §5.2): assigns nonces and writes the raw commitment
//! `0x01 ‖ messageId` → `0x01`, which TesseraInbox on Sepolia proves with ICS23.

pub mod contract;
pub mod msg;

pub use contract::{execute, instantiate, query};

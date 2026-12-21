//! Message format and identity (SPEC.md §4).

use cosmwasm_schema::cw_serde;
use cosmwasm_std::{HexBinary, Uint64};
use thiserror::Error;

use crate::{bytes32, keccak256};

pub const VERSION: u8 = 1;
pub const MAX_PAYLOAD: usize = 1024;

#[derive(Error, Debug, PartialEq, Eq)]
pub enum MessageError {
    #[error("{0} must be 32 bytes")]
    NotBytes32(&'static str),
    #[error("unsupported message version {0}")]
    Version(u8),
    #[error("payload is {0} bytes, the maximum is 1024")]
    PayloadTooLarge(usize),
}

/// `domain = keccak256(utf8(caip2))` (SPEC §4.1).
pub fn domain(caip2: &str) -> [u8; 32] {
    keccak256(caip2.as_bytes())
}

/// A cross-chain message (SPEC §4.3). Byte fields are hex in JSON; the nonce
/// is a decimal string so JavaScript clients do not lose precision.
#[cw_serde]
pub struct Message {
    pub version: u8,
    pub src_domain: HexBinary,
    pub src_app: HexBinary,
    pub nonce: Uint64,
    pub dst_domain: HexBinary,
    pub dst_app: HexBinary,
    pub payload: HexBinary,
}

impl Message {
    /// Checks lengths and version, so [`Message::message_id`] cannot fail afterwards.
    pub fn validate(&self) -> Result<(), MessageError> {
        if self.version != VERSION {
            return Err(MessageError::Version(self.version));
        }
        for (name, f) in [
            ("src_domain", &self.src_domain),
            ("src_app", &self.src_app),
            ("dst_domain", &self.dst_domain),
            ("dst_app", &self.dst_app),
        ] {
            if f.len() != 32 {
                return Err(MessageError::NotBytes32(name));
            }
        }
        if self.payload.len() > MAX_PAYLOAD {
            return Err(MessageError::PayloadTooLarge(self.payload.len()));
        }
        Ok(())
    }

    /// The 224-byte ABI encoding hashed into the message ID (SPEC §4.4).
    pub fn preimage(&self) -> Result<[u8; 224], MessageError> {
        self.validate()?;
        let word = |b: &HexBinary, n: &'static str| bytes32(b).ok_or(MessageError::NotBytes32(n));
        let mut version = [0u8; 32];
        version[31] = self.version;
        let mut nonce = [0u8; 32];
        nonce[24..].copy_from_slice(&self.nonce.u64().to_be_bytes());
        let words = [
            version,
            word(&self.src_domain, "src_domain")?,
            word(&self.src_app, "src_app")?,
            nonce,
            word(&self.dst_domain, "dst_domain")?,
            word(&self.dst_app, "dst_app")?,
            keccak256(&self.payload),
        ];
        let mut out = [0u8; 224];
        for (dst, w) in out.chunks_exact_mut(32).zip(words) {
            dst.copy_from_slice(&w);
        }
        Ok(out)
    }

    pub fn message_id(&self) -> Result<[u8; 32], MessageError> {
        Ok(keccak256(&self.preimage()?))
    }
}

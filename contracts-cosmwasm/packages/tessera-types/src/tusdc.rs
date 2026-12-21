//! tUSDC transfer payload (SPEC.md §8.2):
//! `abi.encode(uint8 recipientLength, bytes32 recipient, uint256 amount, uint256 fee)`.

use cosmwasm_std::Uint128;
use thiserror::Error;

pub const PAYLOAD_LEN: usize = 128;
pub const FEE_CAP_DIVISOR: u128 = 100;

#[derive(Error, Debug, PartialEq, Eq)]
pub enum PayloadError {
    #[error("payload must be 128 bytes")]
    Length,
    #[error("value does not fit its type")]
    Range,
    #[error("amount must be between 1 and 2^128 - 1")]
    Amount,
    #[error("fee exceeds 1% of the amount")]
    FeeTooHigh,
    #[error("invalid recipient")]
    Recipient,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Transfer {
    pub recipient_length: u8,
    /// Left-aligned, zero-padded on the right.
    pub recipient: [u8; 32],
    pub amount: Uint128,
    pub fee: Uint128,
}

impl Transfer {
    pub fn new(recipient: &[u8], amount: Uint128, fee: Uint128) -> Result<Self, PayloadError> {
        let recipient_length =
            u8::try_from(recipient.len()).map_err(|_| PayloadError::Recipient)?;
        let mut r = [0u8; 32];
        r.get_mut(..recipient.len())
            .ok_or(PayloadError::Recipient)?
            .copy_from_slice(recipient);
        let t = Transfer {
            recipient_length,
            recipient: r,
            amount,
            fee,
        };
        t.check_bounds()?;
        Ok(t)
    }

    pub fn encode(&self) -> [u8; PAYLOAD_LEN] {
        let mut out = [0u8; PAYLOAD_LEN];
        out[31] = self.recipient_length;
        out[32..64].copy_from_slice(&self.recipient);
        out[80..96].copy_from_slice(&self.amount.u128().to_be_bytes());
        out[112..128].copy_from_slice(&self.fee.u128().to_be_bytes());
        out
    }

    /// Strict decoding: like Solidity's `abi.decode`, a word wider than its
    /// type is rejected. Amounts above 2^128 - 1 are rejected (SPEC §8.2).
    pub fn decode(b: &[u8]) -> Result<Self, PayloadError> {
        let b: &[u8; PAYLOAD_LEN] = b.try_into().map_err(|_| PayloadError::Length)?;
        if b[..31].iter().any(|&x| x != 0) || b[64..80].iter().any(|&x| x != 0) {
            return Err(PayloadError::Range);
        }
        if b[96..112].iter().any(|&x| x != 0) {
            return Err(PayloadError::Range);
        }
        let mut recipient = [0u8; 32];
        recipient.copy_from_slice(&b[32..64]);
        let mut a = [0u8; 16];
        a.copy_from_slice(&b[80..96]);
        let mut f = [0u8; 16];
        f.copy_from_slice(&b[112..128]);
        Ok(Transfer {
            recipient_length: b[31],
            recipient,
            amount: Uint128::new(u128::from_be_bytes(a)),
            fee: Uint128::new(u128::from_be_bytes(f)),
        })
    }

    /// Bounds shared by both directions (SPEC §8.2).
    pub fn check_bounds(&self) -> Result<(), PayloadError> {
        if self.amount.is_zero() {
            return Err(PayloadError::Amount);
        }
        if self.fee.u128() > self.amount.u128() / FEE_CAP_DIVISOR {
            return Err(PayloadError::FeeTooHigh);
        }
        match self.recipient_length {
            20 if self.recipient[20..].iter().all(|&x| x == 0) => {}
            32 => {}
            _ => return Err(PayloadError::Recipient),
        }
        if self.recipient.iter().all(|&x| x == 0) {
            return Err(PayloadError::Recipient);
        }
        Ok(())
    }

    /// The meaningful recipient bytes.
    pub fn recipient_bytes(&self) -> &[u8] {
        self.recipient
            .get(..usize::from(self.recipient_length))
            .unwrap_or(&self.recipient)
    }
}

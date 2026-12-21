//! Token bucket refilling linearly to `capacity` over one hour (SPEC.md §8.3).
//! Same arithmetic as contracts-evm/src/libraries/RateLimit.sol.

use cosmwasm_schema::cw_serde;
use cosmwasm_std::{Timestamp, Uint128};

pub const REFILL_PERIOD_SECONDS: u64 = 3600;

#[cw_serde]
pub struct Bucket {
    pub capacity: Uint128,
    pub available: Uint128,
    pub updated_at: u64,
}

impl Bucket {
    pub fn full(capacity: Uint128, now: Timestamp) -> Self {
        Bucket {
            capacity,
            available: capacity,
            updated_at: now.seconds(),
        }
    }

    pub fn current(&self, now: Timestamp) -> Uint128 {
        let elapsed = now.seconds().saturating_sub(self.updated_at);
        let refill = self
            .capacity
            .full_mul(elapsed)
            .checked_div(REFILL_PERIOD_SECONDS.into())
            .unwrap_or_default();
        let total = refill.saturating_add(self.available.into());
        Uint128::try_from(total.min(self.capacity.into())).unwrap_or(self.capacity)
    }

    /// Consumes `amount`, or returns the available amount if it is too large.
    pub fn consume(&mut self, amount: Uint128, now: Timestamp) -> Result<(), Uint128> {
        let avail = self.current(now);
        if amount > avail {
            return Err(avail);
        }
        self.available = avail.saturating_sub(amount);
        self.updated_at = now.seconds();
        Ok(())
    }

    pub fn set_capacity(&mut self, capacity: Uint128, now: Timestamp) {
        self.available = self.current(now).min(capacity);
        self.capacity = capacity;
        self.updated_at = now.seconds();
    }
}

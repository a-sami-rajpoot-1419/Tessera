//! Two-step ownership transfer (SPEC.md §10).

use cosmwasm_std::{Addr, StdError, StdResult, Storage};
use cw_storage_plus::Item;

const OWNER: Item<Addr> = Item::new("owner");
const PENDING_OWNER: Item<Addr> = Item::new("pending_owner");

pub fn init(store: &mut dyn Storage, owner: &Addr) -> StdResult<()> {
    OWNER.save(store, owner)
}

pub fn owner(store: &dyn Storage) -> StdResult<Addr> {
    OWNER.load(store)
}

pub fn pending_owner(store: &dyn Storage) -> StdResult<Option<Addr>> {
    PENDING_OWNER.may_load(store)
}

pub fn is_owner(store: &dyn Storage, who: &Addr) -> StdResult<bool> {
    Ok(OWNER.load(store)? == *who)
}

/// The current owner proposes `new_owner`; nothing changes until it accepts.
pub fn propose(store: &mut dyn Storage, new_owner: &Addr) -> StdResult<()> {
    PENDING_OWNER.save(store, new_owner)
}

/// Returns `false` (and changes nothing) unless `who` is the pending owner.
pub fn accept(store: &mut dyn Storage, who: &Addr) -> StdResult<bool> {
    match PENDING_OWNER.may_load(store)? {
        Some(p) if p == *who => {
            OWNER.save(store, who)?;
            PENDING_OWNER.remove(store);
            Ok(true)
        }
        Some(_) | None => Ok(false),
    }
}

/// Error for callers that are not the owner.
pub fn unauthorized() -> StdError {
    StdError::msg("unauthorized")
}

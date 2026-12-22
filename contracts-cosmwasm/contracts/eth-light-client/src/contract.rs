use cosmwasm_std::{
    entry_point, to_json_binary, Binary, Deps, DepsMut, Env, HashFunction, HexBinary, MessageInfo,
    Response, StdError, StdResult, Storage, Uint64, BLS12_381_G1_GENERATOR,
};
use cw_storage_plus::{Item, Map};
use tessera_types::interfaces::StateRootResponse;
use tessera_types::{bytes32, ownership};

use crate::msg::{
    ConfigResponse, ExecuteMsg, ExecutionBlock, FinalizedHeader, Fork, InstantiateMsg,
    LightClientHeader, LightClientUpdate, QueryMsg, StoreResponse, SyncCommittee,
};
use crate::ssz::{self, Root, PUBKEY_LEN, SYNC_COMMITTEE_SIZE};

// Mainnet preset, used by Sepolia.
pub const SLOTS_PER_EPOCH: u64 = 32;
pub const SLOTS_PER_PERIOD: u64 = SLOTS_PER_EPOCH * 256;
pub const SECONDS_PER_SLOT: u64 = 12;

/// ⌈2/3 × 512⌉. The spec's `MIN_SYNC_COMMITTEE_PARTICIPANTS` is 1; a finalized
/// update with fewer than 2/3 participation would not be applied by the spec
/// either, so this client rejects it outright (SPEC §7.1).
pub const MIN_PARTICIPANTS: u32 = 342;

// Gloas generalized indices (consensus-specs gloas/light-client/sync-protocol.md, spike S4).
pub const FINALIZED_ROOT_GINDEX: u64 = 735;
pub const CURRENT_SYNC_COMMITTEE_GINDEX: u64 = 2945;
pub const NEXT_SYNC_COMMITTEE_GINDEX: u64 = 2946;
pub const EXECUTION_BLOCK_HASH_GINDEX: u64 = 2856;

const DOMAIN_SYNC_COMMITTEE: [u8; 4] = [7, 0, 0, 0];
/// Ethereum's proof-of-possession BLS ciphersuite.
const DST: &[u8] = b"BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_";

// RLP field positions in an execution block header (stable since Frontier).
const RLP_STATE_ROOT: usize = 3;
const RLP_NUMBER: usize = 8;
const RLP_TIMESTAMP: usize = 11;

#[cosmwasm_schema::cw_serde]
struct Config {
    genesis_validators_root: HexBinary,
    genesis_time: u64,
    forks: Vec<Fork>,
}

#[cosmwasm_schema::cw_serde]
struct Store {
    finalized_slot: u64,
    current_root: HexBinary,
    next_root: Option<HexBinary>,
}

#[cosmwasm_schema::cw_serde]
struct Finalized {
    beacon_root: HexBinary,
    execution_block_hash: HexBinary,
}

const CONFIG: Item<Config> = Item::new("config");
const STORE: Item<Store> = Item::new("store");
const FINALIZED: Map<u64, Finalized> = Map::new("finalized");
const EXECUTION: Map<u64, ExecutionBlock> = Map::new("execution");
// Committee public keys (512 × 48 bytes, then the 48-byte aggregate) are kept raw:
// 24.6 KB that every signature check reads, so no JSON or base64 on top.
const CURRENT_COMMITTEE: &[u8] = b"committee_current";
const NEXT_COMMITTEE: &[u8] = b"committee_next";

fn err(s: impl Into<String>) -> StdError {
    StdError::msg(s.into())
}

fn root(b: &HexBinary, what: &str) -> StdResult<Root> {
    bytes32(b.as_slice()).ok_or_else(|| err(format!("{what} must be 32 bytes")))
}

fn roots(v: &[HexBinary], what: &str) -> StdResult<Vec<Root>> {
    v.iter().map(|b| root(b, what)).collect()
}

fn period(slot: u64) -> u64 {
    slot.checked_div(SLOTS_PER_PERIOD).unwrap_or(0)
}

fn header_root(h: &LightClientHeader) -> StdResult<Root> {
    let b = &h.beacon;
    Ok(ssz::beacon_header_root(
        b.slot.u64(),
        b.proposer_index.u64(),
        &root(&b.parent_root, "parent_root")?,
        &root(&b.state_root, "state_root")?,
        &root(&b.body_root, "body_root")?,
    ))
}

/// Gloas `is_valid_light_client_header`: the execution block hash is proven
/// against the beacon block body root.
fn check_header(h: &LightClientHeader) -> StdResult<()> {
    let leaf = root(&h.execution_block_hash, "execution_block_hash")?;
    let branch = roots(&h.execution_branch, "execution_branch")?;
    if !ssz::is_valid_branch(
        &leaf,
        &branch,
        EXECUTION_BLOCK_HASH_GINDEX,
        &root(&h.beacon.body_root, "body_root")?,
    ) {
        return Err(err("invalid execution branch"));
    }
    Ok(())
}

/// Validates a committee's shape and returns its raw storage form and root.
fn committee(c: &SyncCommittee) -> StdResult<(Vec<u8>, Root)> {
    if c.pubkeys.len() != SYNC_COMMITTEE_SIZE {
        return Err(err("sync committee must have 512 public keys"));
    }
    let mut raw = Vec::with_capacity(
        SYNC_COMMITTEE_SIZE
            .saturating_add(1)
            .saturating_mul(PUBKEY_LEN),
    );
    for pk in c.pubkeys.iter().chain(std::iter::once(&c.aggregate_pubkey)) {
        if pk.len() != PUBKEY_LEN {
            return Err(err("public keys must be 48 bytes"));
        }
        raw.extend_from_slice(pk.as_slice());
    }
    let (keys, agg) = raw.split_at(SYNC_COMMITTEE_SIZE.saturating_mul(PUBKEY_LEN));
    let r = ssz::sync_committee_root(keys, agg).ok_or_else(|| err("bad sync committee"))?;
    Ok((raw, r))
}

fn current_slot(env: &Env, cfg: &Config) -> StdResult<u64> {
    env.block
        .time
        .seconds()
        .checked_sub(cfg.genesis_time)
        .and_then(|s| s.checked_div(SECONDS_PER_SLOT))
        .ok_or_else(|| err("block time is before beacon genesis"))
}

fn fork_version_at(cfg: &Config, slot: u64) -> StdResult<[u8; 4]> {
    let epoch = slot.checked_div(SLOTS_PER_EPOCH).unwrap_or(0);
    let fork = cfg
        .forks
        .iter()
        .rev()
        .find(|f| f.epoch.u64() <= epoch)
        .ok_or_else(|| err(format!("no fork version for epoch {epoch}")))?;
    fork.version
        .as_slice()
        .try_into()
        .map_err(|_| err("fork version must be 4 bytes"))
}

fn validate_forks(forks: &[Fork]) -> StdResult<()> {
    if forks.is_empty() {
        return Err(err("fork schedule is empty"));
    }
    if forks.iter().any(|f| f.version.len() != 4) {
        return Err(err("fork version must be 4 bytes"));
    }
    if forks.windows(2).any(|w| match w {
        [a, b] => a.epoch >= b.epoch,
        _ => false,
    }) {
        return Err(err("fork epochs must increase"));
    }
    Ok(())
}

#[entry_point]
pub fn instantiate(
    deps: DepsMut,
    _env: Env,
    _info: MessageInfo,
    msg: InstantiateMsg,
) -> StdResult<Response> {
    ownership::init(deps.storage, &deps.api.addr_validate(&msg.owner)?)?;
    root(&msg.genesis_validators_root, "genesis_validators_root")?;
    validate_forks(&msg.fork_schedule)?;

    let b = &msg.bootstrap;
    let slot = b.header.beacon.slot.u64();
    let last_fork = msg.fork_schedule.last().map(|f| f.epoch.u64()).unwrap_or(0);
    if slot.checked_div(SLOTS_PER_EPOCH).unwrap_or(0) < last_fork {
        return Err(err(
            "bootstrap must be in the last scheduled fork (Gloas layout)",
        ));
    }
    let header_root = header_root(&b.header)?;
    if header_root != root(&msg.trusted_block_root, "trusted_block_root")? {
        return Err(err(
            "bootstrap header does not match the trusted block root",
        ));
    }
    check_header(&b.header)?;
    let (raw, committee_root) = committee(&b.current_sync_committee)?;
    if !ssz::is_valid_branch(
        &committee_root,
        &roots(
            &b.current_sync_committee_branch,
            "current_sync_committee_branch",
        )?,
        CURRENT_SYNC_COMMITTEE_GINDEX,
        &root(&b.header.beacon.state_root, "state_root")?,
    ) {
        return Err(err("invalid current sync committee branch"));
    }

    CONFIG.save(
        deps.storage,
        &Config {
            genesis_validators_root: msg.genesis_validators_root,
            genesis_time: msg.genesis_time.u64(),
            forks: msg.fork_schedule,
        },
    )?;
    deps.storage.set(CURRENT_COMMITTEE, &raw);
    STORE.save(
        deps.storage,
        &Store {
            finalized_slot: slot,
            current_root: committee_root.into(),
            next_root: None,
        },
    )?;
    FINALIZED.save(
        deps.storage,
        slot,
        &Finalized {
            beacon_root: header_root.into(),
            execution_block_hash: b.header.execution_block_hash.clone(),
        },
    )?;
    Ok(Response::new()
        .add_attribute("action", "instantiate")
        .add_attribute("slot", slot.to_string())
        .add_attribute("block_root", HexBinary::from(header_root).to_hex()))
}

#[entry_point]
pub fn execute(deps: DepsMut, env: Env, info: MessageInfo, msg: ExecuteMsg) -> StdResult<Response> {
    match msg {
        ExecuteMsg::Update { update } => process_update(deps, &env, &update),
        ExecuteMsg::ProveExecutionHeader { slot, rlp_header } => {
            prove_execution_header(deps, slot.u64(), &rlp_header)
        }
        ExecuteMsg::AddFork { fork } => {
            ensure_owner(deps.storage, &info)?;
            let mut cfg = CONFIG.load(deps.storage)?;
            let now_epoch = current_slot(&env, &cfg)?
                .checked_div(SLOTS_PER_EPOCH)
                .unwrap_or(0);
            if fork.epoch.u64() <= now_epoch {
                return Err(err("a fork can only be added for a future epoch"));
            }
            cfg.forks.push(fork.clone());
            validate_forks(&cfg.forks)?;
            CONFIG.save(deps.storage, &cfg)?;
            Ok(Response::new()
                .add_attribute("action", "add_fork")
                .add_attribute("epoch", fork.epoch.to_string())
                .add_attribute("version", fork.version.to_hex()))
        }
        ExecuteMsg::ProposeOwner { owner } => {
            ensure_owner(deps.storage, &info)?;
            ownership::propose(deps.storage, &deps.api.addr_validate(&owner)?)?;
            Ok(Response::new().add_attribute("action", "propose_owner"))
        }
        ExecuteMsg::AcceptOwner {} => {
            if !ownership::accept(deps.storage, &info.sender)? {
                return Err(ownership::unauthorized());
            }
            Ok(Response::new().add_attribute("action", "accept_owner"))
        }
    }
}

fn ensure_owner(store: &dyn Storage, info: &MessageInfo) -> StdResult<()> {
    if ownership::is_owner(store, &info.sender)? {
        Ok(())
    } else {
        Err(ownership::unauthorized())
    }
}

/// consensus-specs `validate_light_client_update` followed by
/// `apply_light_client_update`, for finalized updates only.
fn process_update(deps: DepsMut, env: &Env, u: &LightClientUpdate) -> StdResult<Response> {
    let cfg = CONFIG.load(deps.storage)?;
    let mut store = STORE.load(deps.storage)?;

    // Participation.
    let bits = u.sync_aggregate.sync_committee_bits.as_slice();
    if bits.len() != SYNC_COMMITTEE_SIZE / 8 {
        return Err(err("sync_committee_bits must be 64 bytes"));
    }
    let participants: u32 = bits.iter().map(|b| b.count_ones()).sum();
    if participants < MIN_PARTICIPANTS {
        return Err(err(format!(
            "{participants} sync committee participants, {MIN_PARTICIPANTS} required"
        )));
    }

    // Slot ordering: current ≥ signature > attested ≥ finalized.
    let sig_slot = u.signature_slot.u64();
    let att_slot = u.attested_header.beacon.slot.u64();
    let fin_slot = u.finalized_header.beacon.slot.u64();
    if !(current_slot(env, &cfg)? >= sig_slot && sig_slot > att_slot && att_slot >= fin_slot) {
        return Err(err("slots out of order"));
    }

    // Periods.
    let store_period = period(store.finalized_slot);
    let sig_period = period(sig_slot);
    let next_known = store.next_root.is_some();
    let in_range = sig_period == store_period
        || (next_known && Some(sig_period) == store_period.checked_add(1));
    if !in_range {
        return Err(err(
            "signature period is not the current or known next period",
        ));
    }
    let att_period = period(att_slot);
    let provides_next =
        !next_known && u.next_sync_committee.is_some() && att_period == store_period;
    if !(fin_slot > store.finalized_slot || provides_next) {
        return Err(err("update does not advance the client"));
    }

    // Headers and branches.
    check_header(&u.attested_header)?;
    check_header(&u.finalized_header)?;
    let att_state_root = root(&u.attested_header.beacon.state_root, "state_root")?;
    let fin_root = header_root(&u.finalized_header)?;
    if !ssz::is_valid_branch(
        &fin_root,
        &roots(&u.finality_branch, "finality_branch")?,
        FINALIZED_ROOT_GINDEX,
        &att_state_root,
    ) {
        return Err(err("invalid finality branch"));
    }
    let next = match (&u.next_sync_committee, &u.next_sync_committee_branch) {
        (Some(c), Some(branch)) => {
            let (raw, r) = committee(c)?;
            if att_period == store_period {
                if let Some(known) = &store.next_root {
                    if known.as_slice() != r {
                        return Err(err("next sync committee differs from the known one"));
                    }
                }
            }
            if !ssz::is_valid_branch(
                &r,
                &roots(branch, "next_sync_committee_branch")?,
                NEXT_SYNC_COMMITTEE_GINDEX,
                &att_state_root,
            ) {
                return Err(err("invalid next sync committee branch"));
            }
            Some((raw, r))
        }
        (None, None) => None,
        _ => return Err(err("next sync committee and its branch go together")),
    };

    // Signature by the committee of the signature period.
    let committee_key = if sig_period == store_period {
        CURRENT_COMMITTEE
    } else {
        NEXT_COMMITTEE
    };
    let keys = deps
        .storage
        .get(committee_key)
        .ok_or_else(|| err("sync committee not stored"))?;
    let mut signers = Vec::with_capacity(PUBKEY_LEN.saturating_mul(SYNC_COMMITTEE_SIZE));
    for (i, pk) in keys
        .chunks_exact(PUBKEY_LEN)
        .take(SYNC_COMMITTEE_SIZE)
        .enumerate()
    {
        let byte = bits.get(i / 8).copied().unwrap_or(0);
        if (byte >> (i % 8)) & 1 == 1 {
            signers.extend_from_slice(pk);
        }
    }
    let aggregate = deps.api.bls12_381_aggregate_g1(&signers)?;
    let fork_version = fork_version_at(&cfg, sig_slot.saturating_sub(1))?;
    let gvr = root(&cfg.genesis_validators_root, "genesis_validators_root")?;
    let domain = ssz::compute_domain(DOMAIN_SYNC_COMMITTEE, fork_version, &gvr);
    let message = ssz::signing_root(&header_root(&u.attested_header)?, &domain);
    let hashed = deps
        .api
        .bls12_381_hash_to_g2(HashFunction::Sha256, &message, DST)?;
    let signature = u.sync_aggregate.sync_committee_signature.as_slice();
    if signature.len() != 96 {
        return Err(err("sync committee signature must be 96 bytes"));
    }
    if !deps.api.bls12_381_pairing_equality(
        &BLS12_381_G1_GENERATOR,
        signature,
        &aggregate,
        &hashed,
    )? {
        return Err(err("invalid sync committee signature"));
    }

    // Apply.
    let fin_period = period(fin_slot);
    let mut rotated = false;
    if !next_known {
        if fin_period != store_period {
            return Err(err(
                "finalized period must be the store period while the next committee is unknown",
            ));
        }
        if let Some((raw, r)) = next {
            deps.storage.set(NEXT_COMMITTEE, &raw);
            store.next_root = Some(r.into());
        }
    } else if Some(fin_period) == store_period.checked_add(1) {
        let current = deps
            .storage
            .get(NEXT_COMMITTEE)
            .ok_or_else(|| err("next sync committee not stored"))?;
        deps.storage.set(CURRENT_COMMITTEE, &current);
        store.current_root = store.next_root.take().unwrap_or_default();
        match next {
            Some((raw, r)) => {
                deps.storage.set(NEXT_COMMITTEE, &raw);
                store.next_root = Some(r.into());
            }
            None => deps.storage.remove(NEXT_COMMITTEE),
        }
        rotated = true;
    }
    if fin_slot > store.finalized_slot {
        store.finalized_slot = fin_slot;
        FINALIZED.save(
            deps.storage,
            fin_slot,
            &Finalized {
                beacon_root: fin_root.into(),
                execution_block_hash: u.finalized_header.execution_block_hash.clone(),
            },
        )?;
    }
    STORE.save(deps.storage, &store)?;

    Ok(Response::new()
        .add_attribute("action", "update")
        .add_attribute("finalized_slot", store.finalized_slot.to_string())
        .add_attribute(
            "execution_block_hash",
            u.finalized_header.execution_block_hash.to_hex(),
        )
        .add_attribute("participants", participants.to_string())
        .add_attribute("rotated", rotated.to_string()))
}

/// RLP unsigned integer: big-endian, no leading zero, at most 8 bytes.
fn rlp_u64(item: Option<&mpt::rlp::Item<'_>>, what: &str) -> StdResult<u64> {
    let bytes = item
        .ok_or_else(|| err(format!("header has no {what}")))?
        .bytes()
        .map_err(|e| err(format!("{what}: {e}")))?;
    if bytes.len() > 8 || bytes.first() == Some(&0) {
        return Err(err(format!("{what} is not a canonical uint64")));
    }
    Ok(bytes.iter().fold(0u64, |acc, &b| (acc << 8) | u64::from(b)))
}

fn prove_execution_header(deps: DepsMut, slot: u64, rlp_header: &HexBinary) -> StdResult<Response> {
    let fin = FINALIZED
        .may_load(deps.storage, slot)?
        .ok_or_else(|| err(format!("no finalized header at slot {slot}")))?;
    if mpt::keccak256(rlp_header.as_slice()) != fin.execution_block_hash.as_slice() {
        return Err(err(
            "header does not hash to the finalized execution block hash",
        ));
    }
    let item = mpt::rlp::decode(rlp_header.as_slice()).map_err(|e| err(e.to_string()))?;
    let fields = item.list().map_err(|e| err(e.to_string()))?;
    let state_root = fields
        .get(RLP_STATE_ROOT)
        .ok_or_else(|| err("header has no state root"))?
        .bytes()
        .map_err(|e| err(e.to_string()))?;
    let state_root = bytes32(state_root).ok_or_else(|| err("state root must be 32 bytes"))?;
    let number = rlp_u64(fields.get(RLP_NUMBER), "number")?;
    let timestamp = rlp_u64(fields.get(RLP_TIMESTAMP), "timestamp")?;

    if let Some(existing) = EXECUTION.may_load(deps.storage, number)? {
        if existing.block_hash != fin.execution_block_hash {
            // Two finalized blocks at one height would be a consensus failure.
            return Err(err(format!("a different block {number} is already proven")));
        }
        return Ok(Response::new()
            .add_attribute("action", "prove_execution_header")
            .add_attribute("block_number", number.to_string())
            .add_attribute("already_proven", "true"));
    }
    EXECUTION.save(
        deps.storage,
        number,
        &ExecutionBlock {
            block_number: number,
            block_hash: fin.execution_block_hash,
            state_root: state_root.into(),
            timestamp,
            slot: Uint64::new(slot),
        },
    )?;
    Ok(Response::new()
        .add_attribute("action", "prove_execution_header")
        .add_attribute("block_number", number.to_string())
        .add_attribute("state_root", HexBinary::from(state_root).to_hex()))
}

#[entry_point]
pub fn query(deps: Deps, _env: Env, msg: QueryMsg) -> StdResult<Binary> {
    match msg {
        QueryMsg::StateRoot { block_number } => {
            let b = load_execution(deps, block_number)?;
            to_json_binary(&StateRootResponse {
                state_root: b.state_root,
            })
        }
        QueryMsg::ExecutionBlock { block_number } => {
            to_json_binary(&load_execution(deps, block_number)?)
        }
        QueryMsg::Finalized { slot } => {
            let f = FINALIZED
                .may_load(deps.storage, slot.u64())?
                .ok_or_else(|| err(format!("no finalized header at slot {slot}")))?;
            to_json_binary(&finalized_header(slot.u64(), f))
        }
        QueryMsg::Store {} => {
            let s = STORE.load(deps.storage)?;
            let f = FINALIZED.load(deps.storage, s.finalized_slot)?;
            to_json_binary(&StoreResponse {
                finalized: finalized_header(s.finalized_slot, f),
                current_sync_committee_root: s.current_root,
                next_sync_committee_root: s.next_root,
                period: Uint64::new(period(s.finalized_slot)),
            })
        }
        QueryMsg::Config {} => {
            let c = CONFIG.load(deps.storage)?;
            to_json_binary(&ConfigResponse {
                owner: ownership::owner(deps.storage)?.to_string(),
                pending_owner: ownership::pending_owner(deps.storage)?.map(|a| a.to_string()),
                genesis_validators_root: c.genesis_validators_root,
                genesis_time: Uint64::new(c.genesis_time),
                fork_schedule: c.forks,
            })
        }
    }
}

fn load_execution(deps: Deps, block_number: u64) -> StdResult<ExecutionBlock> {
    EXECUTION
        .may_load(deps.storage, block_number)?
        .ok_or_else(|| err(format!("execution block {block_number} is not proven")))
}

fn finalized_header(slot: u64, f: Finalized) -> FinalizedHeader {
    FinalizedHeader {
        slot: Uint64::new(slot),
        beacon_root: f.beacon_root,
        execution_block_hash: f.execution_block_hash,
    }
}

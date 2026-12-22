//! Messages. Light-client objects use the field names of the beacon API
//! (`/eth/v1/beacon/light_client/*`), so a relayer passes them through with only
//! the `0x` prefixes removed. Slots are decimal strings there and here (`Uint64`).

use cosmwasm_schema::{cw_serde, QueryResponses};
use cosmwasm_std::{HexBinary, Uint64};
use tessera_types::interfaces::StateRootResponse;

#[cw_serde]
pub struct BeaconBlockHeader {
    pub slot: Uint64,
    pub proposer_index: Uint64,
    pub parent_root: HexBinary,
    pub state_root: HexBinary,
    pub body_root: HexBinary,
}

/// Gloas `LightClientHeader` (consensus-specs `gloas/light-client/sync-protocol.md`).
#[cw_serde]
pub struct LightClientHeader {
    pub beacon: BeaconBlockHeader,
    pub execution_block_hash: HexBinary,
    pub execution_branch: Vec<HexBinary>,
}

#[cw_serde]
pub struct SyncCommittee {
    /// 512 compressed G1 public keys, 48 bytes each.
    pub pubkeys: Vec<HexBinary>,
    pub aggregate_pubkey: HexBinary,
}

#[cw_serde]
pub struct SyncAggregate {
    /// Bitvector[512], 64 bytes, bit i of the committee at byte i / 8, bit i % 8.
    pub sync_committee_bits: HexBinary,
    /// 96-byte compressed G2 signature.
    pub sync_committee_signature: HexBinary,
}

#[cw_serde]
pub struct LightClientBootstrap {
    pub header: LightClientHeader,
    pub current_sync_committee: SyncCommittee,
    pub current_sync_committee_branch: Vec<HexBinary>,
}

/// A finality update or a sync-committee update. Only the finalized path is
/// supported, so `finalized_header` and `finality_branch` are always required.
#[cw_serde]
pub struct LightClientUpdate {
    pub attested_header: LightClientHeader,
    pub next_sync_committee: Option<SyncCommittee>,
    pub next_sync_committee_branch: Option<Vec<HexBinary>>,
    pub finalized_header: LightClientHeader,
    pub finality_branch: Vec<HexBinary>,
    pub sync_aggregate: SyncAggregate,
    pub signature_slot: Uint64,
}

#[cw_serde]
pub struct Fork {
    pub epoch: Uint64,
    /// 4-byte fork version.
    pub version: HexBinary,
}

#[cw_serde]
pub struct InstantiateMsg {
    pub owner: String,
    pub genesis_validators_root: HexBinary,
    /// Beacon genesis time, Unix seconds.
    pub genesis_time: Uint64,
    /// Fork versions by activation epoch, ascending. The bootstrap must be in the
    /// last one, whose SSZ layout (Gloas) the contract implements.
    pub fork_schedule: Vec<Fork>,
    /// The trusted checkpoint (weak subjectivity): the bootstrap header must hash to it.
    pub trusted_block_root: HexBinary,
    pub bootstrap: LightClientBootstrap,
}

#[cw_serde]
pub enum ExecuteMsg {
    /// Apply a finalized update. Permissionless: only a valid sync-committee
    /// signature can advance the client.
    Update {
        update: Box<LightClientUpdate>,
    },
    /// Record the state root of an execution block the client has finalized.
    /// `rlp_header` must hash to the execution block hash finalized at `slot`.
    ProveExecutionHeader {
        slot: Uint64,
        rlp_header: HexBinary,
    },
    /// Owner: schedule a fork version for a future epoch with the same SSZ layout.
    AddFork {
        fork: Fork,
    },
    ProposeOwner {
        owner: String,
    },
    AcceptOwner {},
}

#[cw_serde]
#[derive(QueryResponses)]
pub enum QueryMsg {
    /// Same shape as `tessera_types::interfaces::EthLightClientQueryMsg::StateRoot`,
    /// which the inbox sends.
    #[returns(StateRootResponse)]
    StateRoot { block_number: u64 },
    #[returns(ExecutionBlock)]
    ExecutionBlock { block_number: u64 },
    #[returns(FinalizedHeader)]
    Finalized { slot: Uint64 },
    #[returns(StoreResponse)]
    Store {},
    #[returns(ConfigResponse)]
    Config {},
}

#[cw_serde]
pub struct FinalizedHeader {
    pub slot: Uint64,
    pub beacon_root: HexBinary,
    pub execution_block_hash: HexBinary,
}

#[cw_serde]
pub struct ExecutionBlock {
    pub block_number: u64,
    pub block_hash: HexBinary,
    pub state_root: HexBinary,
    pub timestamp: u64,
    /// Beacon slot whose finalized header committed to this block.
    pub slot: Uint64,
}

#[cw_serde]
pub struct StoreResponse {
    pub finalized: FinalizedHeader,
    pub current_sync_committee_root: HexBinary,
    pub next_sync_committee_root: Option<HexBinary>,
    /// Sync-committee period of the finalized header.
    pub period: Uint64,
}

#[cw_serde]
pub struct ConfigResponse {
    pub owner: String,
    pub pending_owner: Option<String>,
    pub genesis_validators_root: HexBinary,
    pub genesis_time: Uint64,
    pub fork_schedule: Vec<Fork>,
}

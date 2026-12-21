//! Messages exchanged between Tessera contracts.

use cosmwasm_schema::{cw_serde, QueryResponses};
use cosmwasm_std::HexBinary;

/// Execute message every destination app accepts from the inbox.
#[cw_serde]
pub enum AppExecuteMsg {
    OnMessage {
        src_domain: HexBinary,
        src_app: HexBinary,
        payload: HexBinary,
        /// Account that executed the message; receives the fee.
        executor: String,
    },
}

/// Execute message the outbox accepts from registered apps.
#[cw_serde]
pub enum OutboxSendMsg {
    Send {
        dst_domain: HexBinary,
        dst_app: HexBinary,
        payload: HexBinary,
    },
}

/// Query the inbox makes to the Ethereum light client.
#[cw_serde]
#[derive(QueryResponses)]
pub enum EthLightClientQueryMsg {
    /// State root of a proven, finalized Sepolia execution block.
    #[returns(StateRootResponse)]
    StateRoot { block_number: u64 },
}

#[cw_serde]
pub struct StateRootResponse {
    pub state_root: HexBinary,
}

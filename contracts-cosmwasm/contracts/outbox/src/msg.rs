use cosmwasm_schema::{cw_serde, QueryResponses};
use cosmwasm_std::{HexBinary, Uint64};

#[cw_serde]
pub struct InstantiateMsg {
    /// This chain's domain: keccak256 of its CAIP-2 id (SPEC §4.1).
    pub local_domain: HexBinary,
    pub owner: String,
}

#[cw_serde]
pub enum ExecuteMsg {
    /// Send a message from the calling (registered) app.
    Send {
        dst_domain: HexBinary,
        dst_app: HexBinary,
        payload: HexBinary,
    },
    SetApp {
        app: String,
        enabled: bool,
    },
    ProposeOwner {
        owner: String,
    },
    AcceptOwner {},
}

#[cw_serde]
#[derive(QueryResponses)]
pub enum QueryMsg {
    #[returns(bool)]
    Commitment { id: HexBinary },
    #[returns(Uint64)]
    Nonce {},
    #[returns(bool)]
    IsApp { app: String },
    #[returns(ConfigResponse)]
    Config {},
}

#[cw_serde]
pub struct ConfigResponse {
    pub local_domain: HexBinary,
    pub owner: String,
    pub pending_owner: Option<String>,
}

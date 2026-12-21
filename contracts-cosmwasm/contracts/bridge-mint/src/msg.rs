use cosmwasm_schema::{cw_serde, QueryResponses};
use cosmwasm_std::{HexBinary, Uint128};
pub use tessera_types::interfaces::AppExecuteMsg;

#[cw_serde]
pub struct InstantiateMsg {
    pub outbox: String,
    pub inbox: String,
    /// Sepolia domain.
    pub remote_domain: HexBinary,
    /// Sepolia BridgeVault, as a 32-byte app address (left-padded).
    pub remote_app: HexBinary,
    pub subdenom: String,
    pub owner: String,
    pub guardian: String,
    /// Rate-limit capacity per hour, in base units.
    pub rate_limit: Uint128,
}

#[cw_serde]
pub enum ExecuteMsg {
    /// Called by the inbox for a proven message from the Sepolia vault.
    OnMessage {
        src_domain: HexBinary,
        src_app: HexBinary,
        payload: HexBinary,
        executor: String,
    },
    /// Burn the attached wrapped tUSDC and send it to `recipient` on Sepolia.
    /// `fee` (at most 1%) goes to whoever executes the message on Sepolia.
    Burn {
        recipient: HexBinary,
        fee: Uint128,
    },
    Pause {},
    Unpause {},
    SetGuardian {
        guardian: String,
    },
    SetRateLimit {
        capacity: Uint128,
    },
    ProposeOwner {
        owner: String,
    },
    AcceptOwner {},
}

#[cw_serde]
#[derive(QueryResponses)]
pub enum QueryMsg {
    #[returns(ConfigResponse)]
    Config {},
    /// Amount that can be minted right now under the rate limit.
    #[returns(Uint128)]
    RateLimitAvailable {},
    /// Total minted minus total burned: the wrapped supply (invariant I-1).
    #[returns(Uint128)]
    Supply {},
}

#[cw_serde]
pub struct ConfigResponse {
    pub denom: String,
    pub outbox: String,
    pub inbox: String,
    pub remote_domain: HexBinary,
    pub remote_app: HexBinary,
    pub owner: String,
    pub guardian: String,
    pub paused: bool,
    pub rate_limit_capacity: Uint128,
}

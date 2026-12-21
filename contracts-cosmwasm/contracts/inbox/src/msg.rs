use cosmwasm_schema::{cw_serde, QueryResponses};
use cosmwasm_std::HexBinary;
use tessera_types::message::Message;

#[cw_serde]
pub struct InstantiateMsg {
    pub local_domain: HexBinary,
    pub remote_domain: HexBinary,
    /// Sepolia TesseraOutbox address (20 bytes).
    pub remote_outbox: HexBinary,
    /// eth-light-client contract.
    pub light_client: String,
}

#[cw_serde]
pub enum ExecuteMsg {
    /// Prove and execute a message. Anyone may call; the caller earns the fee.
    Execute {
        message: Message,
        block_number: u64,
        /// `accountProof` from eth_getProof(remote_outbox, [slot], block_number).
        account_proof: Vec<HexBinary>,
        /// `storageProof[0].proof` from the same call.
        storage_proof: Vec<HexBinary>,
    },
}

#[cw_serde]
#[derive(QueryResponses)]
pub enum QueryMsg {
    #[returns(bool)]
    Executed { id: HexBinary },
    #[returns(ConfigResponse)]
    Config {},
}

#[cw_serde]
pub struct ConfigResponse {
    pub local_domain: HexBinary,
    pub remote_domain: HexBinary,
    pub remote_outbox: HexBinary,
    pub light_client: String,
}

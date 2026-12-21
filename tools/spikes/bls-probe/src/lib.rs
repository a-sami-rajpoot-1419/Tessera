use cosmwasm_schema::cw_serde;
use cosmwasm_std::{
    entry_point, Binary, DepsMut, Empty, Env, HashFunction, MessageInfo, Response, StdError,
    StdResult, BLS12_381_G1_GENERATOR,
};

/// Ethereum's proof-of-possession ciphersuite for BLS signatures on G2.
const DST: &[u8] = b"BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_";

#[cw_serde]
pub enum ExecuteMsg {
    /// Aggregates the participants' G1 public keys and checks
    /// e(g1, signature) == e(aggregate_pk, H(signing_root)).
    Verify {
        participants: Vec<Binary>,
        signing_root: Binary,
        signature: Binary,
    },
}

#[entry_point]
pub fn instantiate(_d: DepsMut, _e: Env, _i: MessageInfo, _m: Empty) -> StdResult<Response> {
    Ok(Response::new())
}

#[entry_point]
pub fn execute(deps: DepsMut, _e: Env, _i: MessageInfo, msg: ExecuteMsg) -> StdResult<Response> {
    let ExecuteMsg::Verify { participants, signing_root, signature } = msg;
    let mut keys = Vec::with_capacity(participants.len() * 48);
    for pk in &participants {
        keys.extend_from_slice(pk.as_slice());
    }
    let agg = deps.api.bls12_381_aggregate_g1(&keys)?;
    let hashed = deps
        .api
        .bls12_381_hash_to_g2(HashFunction::Sha256, signing_root.as_slice(), DST)?;
    let ok = deps.api.bls12_381_pairing_equality(
        &BLS12_381_G1_GENERATOR,
        signature.as_slice(),
        &agg,
        &hashed,
    )?;
    if !ok {
        return Err(StdError::msg("sync committee signature invalid"));
    }
    Ok(Response::new().add_attribute("participants", participants.len().to_string()))
}

use cosmwasm_schema::cw_serde;
use cosmwasm_std::{
    entry_point, to_json_binary, Binary, Deps, DepsMut, Empty, Env, MessageInfo, Response,
    StdResult,
};
use cw_storage_plus::{Item, Map};

const ITEM: Item<u64> = Item::new("item");
const COMMITMENTS: Map<&[u8], u8> = Map::new("c");

#[cw_serde]
pub enum ExecuteMsg {
    /// Writes ITEM, COMMITMENTS[key] = 1 and a raw storage entry raw_key -> 0x01.
    Write { key: Binary, raw_key: Binary },
}

#[cw_serde]
pub enum QueryMsg {
    Item {},
}

#[entry_point]
pub fn instantiate(_d: DepsMut, _e: Env, _i: MessageInfo, _m: Empty) -> StdResult<Response> {
    Ok(Response::new())
}

#[entry_point]
pub fn execute(deps: DepsMut, _e: Env, _i: MessageInfo, msg: ExecuteMsg) -> StdResult<Response> {
    match msg {
        ExecuteMsg::Write { key, raw_key } => {
            ITEM.save(deps.storage, &42)?;
            COMMITMENTS.save(deps.storage, key.as_slice(), &1)?;
            deps.storage.set(raw_key.as_slice(), &[1]);
            Ok(Response::new())
        }
    }
}

#[entry_point]
pub fn query(deps: Deps, _e: Env, msg: QueryMsg) -> StdResult<Binary> {
    match msg {
        QueryMsg::Item {} => to_json_binary(&ITEM.load(deps.storage)?),
    }
}

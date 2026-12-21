use cosmwasm_std::{
    entry_point, to_json_binary, Addr, Binary, CanonicalAddr, Deps, DepsMut, Env, Event, HexBinary,
    MessageInfo, Response, StdError, StdResult, WasmMsg,
};
use cw_storage_plus::{Item, Map};
use tessera_types::bytes32;
use tessera_types::commitment::sepolia_slot;
use tessera_types::interfaces::{AppExecuteMsg, EthLightClientQueryMsg, StateRootResponse};
use tessera_types::message::Message;

use crate::msg::{ConfigResponse, ExecuteMsg, InstantiateMsg, QueryMsg};

const LOCAL_DOMAIN: Item<HexBinary> = Item::new("local_domain");
const REMOTE_DOMAIN: Item<HexBinary> = Item::new("remote_domain");
const REMOTE_OUTBOX: Item<HexBinary> = Item::new("remote_outbox");
const LIGHT_CLIENT: Item<Addr> = Item::new("light_client");
const EXECUTED: Map<&[u8], bool> = Map::new("executed");

pub const EVENT_EXECUTED: &str = "tessera_message_executed";

fn err(s: impl Into<String>) -> StdError {
    StdError::msg(s.into())
}

#[entry_point]
pub fn instantiate(
    deps: DepsMut,
    _env: Env,
    _info: MessageInfo,
    msg: InstantiateMsg,
) -> StdResult<Response> {
    if msg.local_domain.len() != 32 || msg.remote_domain.len() != 32 {
        return Err(err("domains must be 32 bytes"));
    }
    if msg.remote_outbox.len() != 20 {
        return Err(err("remote_outbox must be a 20-byte EVM address"));
    }
    LOCAL_DOMAIN.save(deps.storage, &msg.local_domain)?;
    REMOTE_DOMAIN.save(deps.storage, &msg.remote_domain)?;
    REMOTE_OUTBOX.save(deps.storage, &msg.remote_outbox)?;
    LIGHT_CLIENT.save(deps.storage, &deps.api.addr_validate(&msg.light_client)?)?;
    Ok(Response::new().add_attribute("action", "instantiate"))
}

#[entry_point]
pub fn execute(
    deps: DepsMut,
    _env: Env,
    info: MessageInfo,
    msg: ExecuteMsg,
) -> StdResult<Response> {
    match msg {
        ExecuteMsg::Execute {
            message,
            block_number,
            account_proof,
            storage_proof,
        } => execute_message(
            deps,
            info,
            message,
            block_number,
            account_proof,
            storage_proof,
        ),
    }
}

fn execute_message(
    deps: DepsMut,
    info: MessageInfo,
    m: Message,
    block_number: u64,
    account_proof: Vec<HexBinary>,
    storage_proof: Vec<HexBinary>,
) -> StdResult<Response> {
    let id = m.message_id().map_err(|e| err(e.to_string()))?;
    if m.src_domain != REMOTE_DOMAIN.load(deps.storage)? {
        return Err(err("wrong source domain"));
    }
    if m.dst_domain != LOCAL_DOMAIN.load(deps.storage)? {
        return Err(err("wrong destination domain"));
    }
    if EXECUTED.has(deps.storage, &id) {
        return Err(err(format!(
            "message {} already executed",
            HexBinary::from(id)
        )));
    }

    // 1. Finalized state root from the light client (SPEC §7.2 step 1).
    let lc = LIGHT_CLIENT.load(deps.storage)?;
    let StateRootResponse { state_root } = deps
        .querier
        .query_wasm_smart(lc, &EthLightClientQueryMsg::StateRoot { block_number })?;
    let state_root =
        bytes32(&state_root).ok_or_else(|| err("light client returned a bad state root"))?;

    // 2-3. Account proof of the Sepolia outbox, then storage proof of the slot.
    let outbox: [u8; 20] = REMOTE_OUTBOX
        .load(deps.storage)?
        .as_slice()
        .try_into()
        .map_err(|_| err("bad remote outbox"))?;
    let to_vecs = |p: Vec<HexBinary>| p.into_iter().map(|n| n.to_vec()).collect::<Vec<_>>();
    let storage_root =
        mpt::verify_account_storage_root(&state_root, &outbox, &to_vecs(account_proof))
            .map_err(|e| err(format!("account proof: {e}")))?;
    let value = mpt::verify_storage(&storage_root, &sepolia_slot(&id), &to_vecs(storage_proof))
        .map_err(|e| err(format!("storage proof: {e}")))?;
    if value != [0x01] {
        return Err(err("commitment value is not 1"));
    }

    // 4. Effects, then the call to the app.
    EXECUTED.save(deps.storage, &id, &true)?;
    let dst = deps
        .api
        .addr_humanize(&CanonicalAddr::from(m.dst_app.as_slice()))?;
    let call = WasmMsg::Execute {
        contract_addr: dst.to_string(),
        msg: to_json_binary(&AppExecuteMsg::OnMessage {
            src_domain: m.src_domain,
            src_app: m.src_app,
            payload: m.payload,
            executor: info.sender.to_string(),
        })?,
        funds: vec![],
    };
    Ok(Response::new().add_message(call).add_event(
        Event::new(EVENT_EXECUTED)
            .add_attribute("id", HexBinary::from(id).to_hex())
            .add_attribute("executor", info.sender)
            .add_attribute("block_number", block_number.to_string()),
    ))
}

#[entry_point]
pub fn query(deps: Deps, _env: Env, msg: QueryMsg) -> StdResult<Binary> {
    match msg {
        QueryMsg::Executed { id } => to_json_binary(&EXECUTED.has(deps.storage, id.as_slice())),
        QueryMsg::Config {} => to_json_binary(&ConfigResponse {
            local_domain: LOCAL_DOMAIN.load(deps.storage)?,
            remote_domain: REMOTE_DOMAIN.load(deps.storage)?,
            remote_outbox: REMOTE_OUTBOX.load(deps.storage)?,
            light_client: LIGHT_CLIENT.load(deps.storage)?.to_string(),
        }),
    }
}

use cosmwasm_std::{
    entry_point, to_json_binary, Binary, Deps, DepsMut, Env, Event, HexBinary, MessageInfo,
    Response, StdError, StdResult, Uint64,
};
use cw_storage_plus::{Item, Map};
use tessera_types::commitment::{neutron_store_key, COMMITMENT_VALUE};
use tessera_types::message::{Message, VERSION};
use tessera_types::{bytes32, ownership};

use crate::msg::{ConfigResponse, ExecuteMsg, InstantiateMsg, QueryMsg};

const LOCAL_DOMAIN: Item<HexBinary> = Item::new("local_domain");
const NONCE: Item<u64> = Item::new("nonce");
const APPS: Map<&cosmwasm_std::Addr, bool> = Map::new("apps");

/// Event the relayer and indexer read. Byte fields are hex.
pub const EVENT_SENT: &str = "tessera_message_sent";

#[entry_point]
pub fn instantiate(
    deps: DepsMut,
    _env: Env,
    _info: MessageInfo,
    msg: InstantiateMsg,
) -> StdResult<Response> {
    if msg.local_domain.len() != 32 {
        return Err(StdError::msg("local_domain must be 32 bytes"));
    }
    let owner = deps.api.addr_validate(&msg.owner)?;
    LOCAL_DOMAIN.save(deps.storage, &msg.local_domain)?;
    NONCE.save(deps.storage, &0)?;
    ownership::init(deps.storage, &owner)?;
    Ok(Response::new()
        .add_attribute("action", "instantiate")
        .add_attribute("owner", owner))
}

#[entry_point]
pub fn execute(
    deps: DepsMut,
    _env: Env,
    info: MessageInfo,
    msg: ExecuteMsg,
) -> StdResult<Response> {
    match msg {
        ExecuteMsg::Send {
            dst_domain,
            dst_app,
            payload,
        } => send(deps, info, dst_domain, dst_app, payload),
        ExecuteMsg::SetApp { app, enabled } => {
            if !ownership::is_owner(deps.storage, &info.sender)? {
                return Err(ownership::unauthorized());
            }
            let app = deps.api.addr_validate(&app)?;
            APPS.save(deps.storage, &app, &enabled)?;
            Ok(Response::new()
                .add_attribute("action", "set_app")
                .add_attribute("app", app)
                .add_attribute("enabled", enabled.to_string()))
        }
        ExecuteMsg::ProposeOwner { owner } => {
            if !ownership::is_owner(deps.storage, &info.sender)? {
                return Err(ownership::unauthorized());
            }
            let owner = deps.api.addr_validate(&owner)?;
            ownership::propose(deps.storage, &owner)?;
            Ok(Response::new()
                .add_attribute("action", "propose_owner")
                .add_attribute("pending_owner", owner))
        }
        ExecuteMsg::AcceptOwner {} => {
            if !ownership::accept(deps.storage, &info.sender)? {
                return Err(ownership::unauthorized());
            }
            Ok(Response::new()
                .add_attribute("action", "accept_owner")
                .add_attribute("owner", info.sender))
        }
    }
}

fn send(
    deps: DepsMut,
    info: MessageInfo,
    dst_domain: HexBinary,
    dst_app: HexBinary,
    payload: HexBinary,
) -> StdResult<Response> {
    if !APPS.may_load(deps.storage, &info.sender)?.unwrap_or(false) {
        return Err(StdError::msg("sender is not a registered app"));
    }
    // Contract addresses on Neutron are 32 bytes (spike S1); that is the src_app.
    let src_app = deps.api.addr_canonicalize(info.sender.as_str())?;
    if bytes32(src_app.as_slice()).is_none() {
        return Err(StdError::msg("app address must be 32 bytes"));
    }
    let nonce = NONCE.load(deps.storage)?;
    let next = nonce
        .checked_add(1)
        .ok_or_else(|| StdError::msg("nonce overflow"))?;
    let m = Message {
        version: VERSION,
        src_domain: LOCAL_DOMAIN.load(deps.storage)?,
        src_app: HexBinary::from(src_app.as_slice()),
        nonce: Uint64::new(nonce),
        dst_domain,
        dst_app,
        payload,
    };
    let id = m.message_id().map_err(|e| StdError::msg(e.to_string()))?;
    NONCE.save(deps.storage, &next)?;
    // Raw write, not cw-storage-plus: the key and value bytes are fixed by the
    // spec because Sepolia verifies them in an ICS23 proof.
    deps.storage.set(&neutron_store_key(&id), COMMITMENT_VALUE);

    let event = Event::new(EVENT_SENT)
        .add_attribute("id", HexBinary::from(id).to_hex())
        .add_attribute("version", m.version.to_string())
        .add_attribute("src_domain", m.src_domain.to_hex())
        .add_attribute("src_app", m.src_app.to_hex())
        .add_attribute("nonce", m.nonce.to_string())
        .add_attribute("dst_domain", m.dst_domain.to_hex())
        .add_attribute("dst_app", m.dst_app.to_hex())
        .add_attribute("payload", m.payload.to_hex());
    Ok(Response::new()
        .add_event(event)
        .set_data(Binary::from(id.as_slice())))
}

#[entry_point]
pub fn query(deps: Deps, _env: Env, msg: QueryMsg) -> StdResult<Binary> {
    match msg {
        QueryMsg::Commitment { id } => {
            let id = bytes32(&id).ok_or_else(|| StdError::msg("id must be 32 bytes"))?;
            to_json_binary(&deps.storage.get(&neutron_store_key(&id)).is_some())
        }
        QueryMsg::Nonce {} => to_json_binary(&Uint64::new(NONCE.load(deps.storage)?)),
        QueryMsg::IsApp { app } => {
            let app = deps.api.addr_validate(&app)?;
            to_json_binary(&APPS.may_load(deps.storage, &app)?.unwrap_or(false))
        }
        QueryMsg::Config {} => to_json_binary(&ConfigResponse {
            local_domain: LOCAL_DOMAIN.load(deps.storage)?,
            owner: ownership::owner(deps.storage)?.to_string(),
            pending_owner: ownership::pending_owner(deps.storage)?.map(|a| a.to_string()),
        }),
    }
}

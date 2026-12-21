use cosmwasm_std::{
    entry_point, to_json_binary, Addr, Binary, CanonicalAddr, Deps, DepsMut, Env, Event, HexBinary,
    MessageInfo, Response, StdError, StdResult, Uint128, WasmMsg,
};
use cw_storage_plus::Item;
use tessera_types::interfaces::OutboxSendMsg;
use tessera_types::ownership;
use tessera_types::rate_limit::Bucket;
use tessera_types::tusdc::Transfer;

use crate::msg::{ConfigResponse, ExecuteMsg, InstantiateMsg, QueryMsg};
use crate::tokenfactory;

const DENOM: Item<String> = Item::new("denom");
const OUTBOX: Item<Addr> = Item::new("outbox");
const INBOX: Item<Addr> = Item::new("inbox");
const REMOTE_DOMAIN: Item<HexBinary> = Item::new("remote_domain");
const REMOTE_APP: Item<HexBinary> = Item::new("remote_app");
const GUARDIAN: Item<Addr> = Item::new("guardian");
const PAUSED: Item<bool> = Item::new("paused");
const BUCKET: Item<Bucket> = Item::new("bucket");
const SUPPLY: Item<Uint128> = Item::new("supply");

fn err(s: impl Into<String>) -> StdError {
    StdError::msg(s.into())
}

#[entry_point]
pub fn instantiate(
    deps: DepsMut,
    env: Env,
    _info: MessageInfo,
    msg: InstantiateMsg,
) -> StdResult<Response> {
    if msg.remote_domain.len() != 32 {
        return Err(err("remote_domain must be 32 bytes"));
    }
    if msg.remote_app.len() != 32 || msg.remote_app.iter().take(12).any(|&b| b != 0) {
        return Err(err("remote_app must be a left-padded 20-byte EVM address"));
    }
    if msg.subdenom.is_empty() {
        return Err(err("subdenom is empty"));
    }
    let me = env.contract.address.to_string();
    let denom = format!("factory/{me}/{}", msg.subdenom);
    DENOM.save(deps.storage, &denom)?;
    OUTBOX.save(deps.storage, &deps.api.addr_validate(&msg.outbox)?)?;
    INBOX.save(deps.storage, &deps.api.addr_validate(&msg.inbox)?)?;
    REMOTE_DOMAIN.save(deps.storage, &msg.remote_domain)?;
    REMOTE_APP.save(deps.storage, &msg.remote_app)?;
    GUARDIAN.save(deps.storage, &deps.api.addr_validate(&msg.guardian)?)?;
    PAUSED.save(deps.storage, &false)?;
    BUCKET.save(deps.storage, &Bucket::full(msg.rate_limit, env.block.time))?;
    SUPPLY.save(deps.storage, &Uint128::zero())?;
    ownership::init(deps.storage, &deps.api.addr_validate(&msg.owner)?)?;
    Ok(Response::new()
        .add_message(tokenfactory::create_denom(&me, &msg.subdenom))
        .add_attribute("action", "instantiate")
        .add_attribute("denom", denom))
}

fn ensure_owner(deps: &DepsMut, who: &Addr) -> StdResult<()> {
    if ownership::is_owner(deps.storage, who)? {
        Ok(())
    } else {
        Err(ownership::unauthorized())
    }
}

fn ensure_not_paused(deps: &DepsMut) -> StdResult<()> {
    if PAUSED.load(deps.storage)? {
        Err(err("paused"))
    } else {
        Ok(())
    }
}

#[entry_point]
pub fn execute(deps: DepsMut, env: Env, info: MessageInfo, msg: ExecuteMsg) -> StdResult<Response> {
    match msg {
        ExecuteMsg::OnMessage {
            src_domain,
            src_app,
            payload,
            executor,
        } => on_message(deps, env, info, src_domain, src_app, payload, executor),
        ExecuteMsg::Burn { recipient, fee } => burn(deps, env, info, recipient, fee),
        ExecuteMsg::Pause {} => {
            let guardian = GUARDIAN.load(deps.storage)?;
            if info.sender != guardian && !ownership::is_owner(deps.storage, &info.sender)? {
                return Err(ownership::unauthorized());
            }
            PAUSED.save(deps.storage, &true)?;
            Ok(Response::new().add_attribute("action", "pause"))
        }
        ExecuteMsg::Unpause {} => {
            ensure_owner(&deps, &info.sender)?;
            PAUSED.save(deps.storage, &false)?;
            Ok(Response::new().add_attribute("action", "unpause"))
        }
        ExecuteMsg::SetGuardian { guardian } => {
            ensure_owner(&deps, &info.sender)?;
            let g = deps.api.addr_validate(&guardian)?;
            GUARDIAN.save(deps.storage, &g)?;
            Ok(Response::new()
                .add_attribute("action", "set_guardian")
                .add_attribute("guardian", g))
        }
        ExecuteMsg::SetRateLimit { capacity } => {
            ensure_owner(&deps, &info.sender)?;
            let mut b = BUCKET.load(deps.storage)?;
            b.set_capacity(capacity, env.block.time);
            BUCKET.save(deps.storage, &b)?;
            Ok(Response::new()
                .add_attribute("action", "set_rate_limit")
                .add_attribute("capacity", capacity))
        }
        ExecuteMsg::ProposeOwner { owner } => {
            ensure_owner(&deps, &info.sender)?;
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

fn on_message(
    deps: DepsMut,
    env: Env,
    info: MessageInfo,
    src_domain: HexBinary,
    src_app: HexBinary,
    payload: HexBinary,
    executor: String,
) -> StdResult<Response> {
    if info.sender != INBOX.load(deps.storage)? {
        return Err(err("only the inbox"));
    }
    ensure_not_paused(&deps)?;
    if src_domain != REMOTE_DOMAIN.load(deps.storage)?
        || src_app != REMOTE_APP.load(deps.storage)?
    {
        return Err(err("unknown source"));
    }
    let t = Transfer::decode(&payload).map_err(|e| err(e.to_string()))?;
    t.check_bounds().map_err(|e| err(e.to_string()))?;
    let recipient = deps
        .api
        .addr_humanize(&CanonicalAddr::from(t.recipient_bytes()))?;
    let executor = deps.api.addr_validate(&executor)?;

    let mut bucket = BUCKET.load(deps.storage)?;
    bucket
        .consume(t.amount, env.block.time)
        .map_err(|avail| err(format!("rate limited: {avail} available")))?;
    BUCKET.save(deps.storage, &bucket)?;
    SUPPLY.update(deps.storage, |s| {
        s.checked_add(t.amount).map_err(StdError::from)
    })?;

    let me = env.contract.address.to_string();
    let denom = DENOM.load(deps.storage)?;
    let to_recipient = t.amount.checked_sub(t.fee)?;
    let mut res = Response::new().add_message(tokenfactory::mint(
        &me,
        &denom,
        to_recipient.u128(),
        recipient.as_str(),
    ));
    if !t.fee.is_zero() {
        res = res.add_message(tokenfactory::mint(
            &me,
            &denom,
            t.fee.u128(),
            executor.as_str(),
        ));
    }
    Ok(res.add_event(
        Event::new("tessera_tusdc_minted")
            .add_attribute("recipient", recipient)
            .add_attribute("amount", to_recipient)
            .add_attribute("executor", executor)
            .add_attribute("fee", t.fee),
    ))
}

fn burn(
    deps: DepsMut,
    env: Env,
    info: MessageInfo,
    recipient: HexBinary,
    fee: Uint128,
) -> StdResult<Response> {
    ensure_not_paused(&deps)?;
    let denom = DENOM.load(deps.storage)?;
    let amount = match info.funds.as_slice() {
        // Coin amounts are Uint256 in CosmWasm 3; bridged amounts are at most 2^128 - 1.
        [c] if c.denom == denom && !c.amount.is_zero() => {
            Uint128::try_from(c.amount).map_err(|_| err("amount exceeds 2^128 - 1"))?
        }
        _ => return Err(err(format!("send exactly one non-zero coin of {denom}"))),
    };
    if recipient.len() != 20 {
        return Err(err("recipient must be a 20-byte EVM address"));
    }
    let t = Transfer::new(&recipient, amount, fee).map_err(|e| err(e.to_string()))?;
    SUPPLY.update(deps.storage, |s| {
        s.checked_sub(amount).map_err(StdError::from)
    })?;

    let me = env.contract.address.to_string();
    let send = WasmMsg::Execute {
        contract_addr: OUTBOX.load(deps.storage)?.to_string(),
        msg: to_json_binary(&OutboxSendMsg::Send {
            dst_domain: REMOTE_DOMAIN.load(deps.storage)?,
            dst_app: REMOTE_APP.load(deps.storage)?,
            payload: HexBinary::from(t.encode().as_slice()),
        })?,
        funds: vec![],
    };
    Ok(Response::new()
        .add_message(tokenfactory::burn(&me, &denom, amount.u128()))
        .add_message(send)
        .add_event(
            Event::new("tessera_tusdc_burned")
                .add_attribute("sender", info.sender)
                .add_attribute("recipient", recipient.to_hex())
                .add_attribute("amount", amount)
                .add_attribute("fee", fee),
        ))
}

#[entry_point]
pub fn query(deps: Deps, env: Env, msg: QueryMsg) -> StdResult<Binary> {
    match msg {
        QueryMsg::Config {} => to_json_binary(&ConfigResponse {
            denom: DENOM.load(deps.storage)?,
            outbox: OUTBOX.load(deps.storage)?.to_string(),
            inbox: INBOX.load(deps.storage)?.to_string(),
            remote_domain: REMOTE_DOMAIN.load(deps.storage)?,
            remote_app: REMOTE_APP.load(deps.storage)?,
            owner: ownership::owner(deps.storage)?.to_string(),
            guardian: GUARDIAN.load(deps.storage)?.to_string(),
            paused: PAUSED.load(deps.storage)?,
            rate_limit_capacity: BUCKET.load(deps.storage)?.capacity,
        }),
        QueryMsg::RateLimitAvailable {} => {
            to_json_binary(&BUCKET.load(deps.storage)?.current(env.block.time))
        }
        QueryMsg::Supply {} => to_json_binary(&SUPPLY.load(deps.storage)?),
    }
}

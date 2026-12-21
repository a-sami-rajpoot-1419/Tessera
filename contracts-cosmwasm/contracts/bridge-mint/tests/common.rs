//! Shared multi-test setup: mock Ethereum light client (state roots set
//! directly), the real inbox, outbox and bridge-mint. Token Factory messages
//! are accepted without effect here; the devnet e2e exercises the real module.
#![allow(dead_code, clippy::unwrap_used, clippy::indexing_slicing)]

use cosmwasm_std::testing::MockApi;
use cosmwasm_std::{
    to_json_binary, Addr, Binary, Deps, DepsMut, Empty, Env, HexBinary, MessageInfo, Response,
    StdResult, Uint128,
};
use cw_multi_test::{App, AppBuilder, ContractWrapper, Executor, StargateAccepting};
use cw_storage_plus::Map;
use tessera_types::interfaces::{EthLightClientQueryMsg, StateRootResponse};
use tessera_types::message::domain;

pub const SEPOLIA: &str = "eip155:31337";
pub const NEUTRON: &str = "cosmos:tessera-local-1";

const ROOTS: Map<u64, HexBinary> = Map::new("roots");

#[cosmwasm_schema::cw_serde]
pub struct SetRoot {
    pub block_number: u64,
    pub state_root: HexBinary,
}

fn lc_instantiate(_: DepsMut, _: Env, _: MessageInfo, _: Empty) -> StdResult<Response> {
    Ok(Response::new())
}
fn lc_execute(deps: DepsMut, _: Env, _: MessageInfo, m: SetRoot) -> StdResult<Response> {
    ROOTS.save(deps.storage, m.block_number, &m.state_root)?;
    Ok(Response::new())
}
fn lc_query(deps: Deps, _: Env, m: EthLightClientQueryMsg) -> StdResult<Binary> {
    match m {
        EthLightClientQueryMsg::StateRoot { block_number } => to_json_binary(&StateRootResponse {
            state_root: ROOTS.load(deps.storage, block_number)?,
        }),
    }
}

pub type TestApp = App<
    cw_multi_test::BankKeeper,
    MockApi,
    cosmwasm_std::testing::MockStorage,
    cw_multi_test::FailingModule<Empty, Empty, Empty>,
    cw_multi_test::WasmKeeper<Empty, Empty>,
    cw_multi_test::StakeKeeper,
    cw_multi_test::DistributionKeeper,
    cw_multi_test::IbcFailingModule,
    cw_multi_test::GovFailingModule,
    StargateAccepting,
>;

pub struct Env2 {
    pub app: TestApp,
    pub lc: Addr,
    pub inbox: Addr,
    pub outbox: Addr,
    pub mint: Addr,
    pub owner: Addr,
    pub guardian: Addr,
}

pub fn setup(remote_outbox: &[u8], remote_app: &[u8; 32], rate_limit: u128) -> Env2 {
    let mut app = AppBuilder::default()
        .with_stargate(StargateAccepting)
        .build(|_, _, _| {});
    let api = MockApi::default();
    let owner = api.addr_make("owner");
    let guardian = api.addr_make("guardian");
    let lc_code = app.store_code(Box::new(ContractWrapper::new(
        lc_execute,
        lc_instantiate,
        lc_query,
    )));
    let inbox_code = app.store_code(Box::new(ContractWrapper::new(
        inbox::execute,
        inbox::instantiate,
        inbox::query,
    )));
    let outbox_code = app.store_code(Box::new(ContractWrapper::new(
        outbox::execute,
        outbox::instantiate,
        outbox::query,
    )));
    let mint_code = app.store_code(Box::new(ContractWrapper::new(
        bridge_mint::execute,
        bridge_mint::instantiate,
        bridge_mint::query,
    )));
    let lc = app
        .instantiate_contract(lc_code, owner.clone(), &Empty {}, &[], "lc", None)
        .unwrap();
    let inbox = app
        .instantiate_contract(
            inbox_code,
            owner.clone(),
            &inbox::msg::InstantiateMsg {
                local_domain: domain(NEUTRON).into(),
                remote_domain: domain(SEPOLIA).into(),
                remote_outbox: HexBinary::from(remote_outbox),
                light_client: lc.to_string(),
            },
            &[],
            "inbox",
            None,
        )
        .unwrap();
    let outbox = app
        .instantiate_contract(
            outbox_code,
            owner.clone(),
            &outbox::msg::InstantiateMsg {
                local_domain: domain(NEUTRON).into(),
                owner: owner.to_string(),
            },
            &[],
            "outbox",
            None,
        )
        .unwrap();
    let mint = app
        .instantiate_contract(
            mint_code,
            owner.clone(),
            &bridge_mint::msg::InstantiateMsg {
                outbox: outbox.to_string(),
                inbox: inbox.to_string(),
                remote_domain: domain(SEPOLIA).into(),
                remote_app: HexBinary::from(remote_app.as_slice()),
                subdenom: "tusdc".into(),
                owner: owner.to_string(),
                guardian: guardian.to_string(),
                rate_limit: Uint128::new(rate_limit),
            },
            &[],
            "bridge-mint",
            None,
        )
        .unwrap();
    app.execute_contract(
        owner.clone(),
        outbox.clone(),
        &outbox::msg::ExecuteMsg::SetApp {
            app: mint.to_string(),
            enabled: true,
        },
        &[],
    )
    .unwrap();
    Env2 {
        app,
        lc,
        inbox,
        outbox,
        mint,
        owner,
        guardian,
    }
}

pub fn set_root(env: &mut Env2, block_number: u64, state_root: HexBinary) {
    let owner = env.owner.clone();
    env.app
        .execute_contract(
            owner,
            env.lc.clone(),
            &SetRoot {
                block_number,
                state_root,
            },
            &[],
        )
        .unwrap();
}

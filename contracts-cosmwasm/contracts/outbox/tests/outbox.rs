#![allow(
    clippy::unwrap_used,
    clippy::indexing_slicing,
    clippy::arithmetic_side_effects,
    clippy::cast_possible_truncation
)]

use cosmwasm_std::testing::MockApi;
use cosmwasm_std::Api;
use cosmwasm_std::{Addr, HexBinary, Uint64};
use cw_multi_test::{App, ContractWrapper, Executor};
use outbox::msg::{ExecuteMsg, InstantiateMsg, QueryMsg};
use tessera_types::commitment::neutron_store_key;
use tessera_types::message::{domain, Message};

struct Env {
    app: App,
    outbox: Addr,
    owner: Addr,
    sender_app: Addr,
}

fn setup() -> Env {
    let mut app = App::default();
    let api = MockApi::default();
    let owner = api.addr_make("owner");
    let code = app.store_code(Box::new(ContractWrapper::new(
        outbox::execute,
        outbox::instantiate,
        outbox::query,
    )));
    let outbox = app
        .instantiate_contract(
            code,
            owner.clone(),
            &InstantiateMsg {
                local_domain: domain("cosmos:tessera-local-1").into(),
                owner: owner.to_string(),
            },
            &[],
            "outbox",
            None,
        )
        .unwrap();
    // MockApi addresses are 32 bytes, like Neutron contract addresses.
    let sender_app = api.addr_make("bridge-mint");
    app.execute_contract(
        owner.clone(),
        outbox.clone(),
        &ExecuteMsg::SetApp {
            app: sender_app.to_string(),
            enabled: true,
        },
        &[],
    )
    .unwrap();
    Env {
        app,
        outbox,
        owner,
        sender_app,
    }
}

fn send(env: &mut Env, payload: &[u8]) -> cosmwasm_std::StdResult<cw_multi_test::AppResponse> {
    env.app.execute_contract(
        env.sender_app.clone(),
        env.outbox.clone(),
        &ExecuteMsg::Send {
            dst_domain: domain("eip155:11155111").into(),
            dst_app: HexBinary::from([7u8; 32]),
            payload: HexBinary::from(payload),
        },
        &[],
    )
}

#[test]
fn send_writes_raw_commitment_and_event() {
    let mut env = setup();
    let res = send(&mut env, b"hello").unwrap();
    let ev = res
        .events
        .iter()
        .find(|e| e.ty == "wasm-tessera_message_sent")
        .unwrap();
    let attr = |k: &str| {
        ev.attributes
            .iter()
            .find(|a| a.key == k)
            .unwrap()
            .value
            .clone()
    };

    let src_app = MockApi::default()
        .addr_canonicalize(env.sender_app.as_str())
        .unwrap();
    let m = Message {
        version: 1,
        src_domain: domain("cosmos:tessera-local-1").into(),
        src_app: HexBinary::from(src_app.as_slice()),
        nonce: Uint64::new(0),
        dst_domain: domain("eip155:11155111").into(),
        dst_app: HexBinary::from([7u8; 32]),
        payload: HexBinary::from(b"hello".as_slice()),
    };
    let id = m.message_id().unwrap();
    assert_eq!(attr("id"), HexBinary::from(id).to_hex());
    assert_eq!(attr("src_app"), m.src_app.to_hex());
    assert_eq!(res.data.unwrap().as_slice(), id.as_slice());

    // The exact raw key/value the Sepolia inbox proves.
    let raw = env
        .app
        .wrap()
        .query_wasm_raw(env.outbox.clone(), neutron_store_key(&id).to_vec())
        .unwrap();
    assert_eq!(raw, Some(vec![0x01]));
    let c: bool = env
        .app
        .wrap()
        .query_wasm_smart(env.outbox.clone(), &QueryMsg::Commitment { id: id.into() })
        .unwrap();
    assert!(c);
    let n: Uint64 = env
        .app
        .wrap()
        .query_wasm_smart(env.outbox.clone(), &QueryMsg::Nonce {})
        .unwrap();
    assert_eq!(n, Uint64::new(1));
}

#[test]
fn nonces_increment() {
    let mut env = setup();
    send(&mut env, b"").unwrap();
    send(&mut env, b"").unwrap();
    let n: Uint64 = env
        .app
        .wrap()
        .query_wasm_smart(env.outbox.clone(), &QueryMsg::Nonce {})
        .unwrap();
    assert_eq!(n, Uint64::new(2));
}

#[test]
fn rejects_unregistered_bad_lengths_and_big_payloads() {
    let mut env = setup();
    let stranger = MockApi::default().addr_make("stranger");
    let msg = ExecuteMsg::Send {
        dst_domain: domain("eip155:11155111").into(),
        dst_app: HexBinary::from([7u8; 32]),
        payload: HexBinary::default(),
    };
    assert!(env
        .app
        .execute_contract(stranger, env.outbox.clone(), &msg, &[])
        .is_err());
    assert!(send(&mut env, &[0u8; 1025]).is_err());
    send(&mut env, &[0u8; 1024]).unwrap();
    let bad = ExecuteMsg::Send {
        dst_domain: HexBinary::from([1u8; 31]),
        dst_app: HexBinary::from([7u8; 32]),
        payload: HexBinary::default(),
    };
    assert!(env
        .app
        .execute_contract(env.sender_app.clone(), env.outbox.clone(), &bad, &[])
        .is_err());
    // Disabled apps can no longer send.
    let owner = env.owner.clone();
    env.app
        .execute_contract(
            owner,
            env.outbox.clone(),
            &ExecuteMsg::SetApp {
                app: env.sender_app.to_string(),
                enabled: false,
            },
            &[],
        )
        .unwrap();
    assert!(send(&mut env, b"").is_err());
}

#[test]
fn owner_only_and_two_step_transfer() {
    let mut env = setup();
    let api = MockApi::default();
    let new_owner = api.addr_make("new-owner");
    let set = ExecuteMsg::SetApp {
        app: new_owner.to_string(),
        enabled: true,
    };
    assert!(env
        .app
        .execute_contract(new_owner.clone(), env.outbox.clone(), &set, &[])
        .is_err());
    let propose = ExecuteMsg::ProposeOwner {
        owner: new_owner.to_string(),
    };
    assert!(env
        .app
        .execute_contract(new_owner.clone(), env.outbox.clone(), &propose, &[])
        .is_err());
    env.app
        .execute_contract(env.owner.clone(), env.outbox.clone(), &propose, &[])
        .unwrap();
    // Not yet owner, and a third party cannot accept.
    assert!(env
        .app
        .execute_contract(new_owner.clone(), env.outbox.clone(), &set, &[])
        .is_err());
    assert!(env
        .app
        .execute_contract(
            env.owner.clone(),
            env.outbox.clone(),
            &ExecuteMsg::AcceptOwner {},
            &[]
        )
        .is_err());
    env.app
        .execute_contract(
            new_owner.clone(),
            env.outbox.clone(),
            &ExecuteMsg::AcceptOwner {},
            &[],
        )
        .unwrap();
    env.app
        .execute_contract(new_owner, env.outbox.clone(), &set, &[])
        .unwrap();
}

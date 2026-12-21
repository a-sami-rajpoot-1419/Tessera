//! Sepolia → Neutron with real proof bytes: a TesseraOutbox commitment recorded
//! on anvil (scripts/fixtures/anvil-lock-proof.sh) is proven through the real
//! inbox (MPT) and executed by the real bridge-mint. Only the light client is
//! a stand-in that returns the recorded state root.
#![allow(
    clippy::unwrap_used,
    clippy::indexing_slicing,
    clippy::arithmetic_side_effects
)]

mod common;

const E18: u128 = 1_000_000_000_000_000_000;

use cosmwasm_std::testing::MockApi;
use cosmwasm_std::{Api, CanonicalAddr, HexBinary, Uint128, Uint64};
use cw_multi_test::Executor;
use serde_json::Value;
use tessera_types::message::Message;

fn fixture() -> Value {
    let p = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/tests/fixtures/anvil-lock.json"
    );
    serde_json::from_str(&std::fs::read_to_string(p).unwrap()).unwrap()
}

fn hx(v: &Value) -> HexBinary {
    HexBinary::from_hex(v.as_str().unwrap().trim_start_matches("0x")).unwrap()
}

struct Case {
    env: common::Env2,
    msg: Message,
    block: u64,
    account_proof: Vec<HexBinary>,
    storage_proof: Vec<HexBinary>,
    recipient: String,
}

fn case(rate_limit: u128) -> Case {
    let f = fixture();
    let outbox = hx(&f["address"]);
    let m = &f["extra"]["message"];
    let msg = Message {
        version: 1,
        src_domain: hx(&m["src_domain"]),
        src_app: hx(&m["src_app"]),
        nonce: Uint64::new(m["nonce"].as_str().unwrap().parse().unwrap()),
        dst_domain: hx(&m["dst_domain"]),
        dst_app: hx(&m["dst_app"]),
        payload: hx(&m["payload"]),
    };
    assert_eq!(
        HexBinary::from(msg.message_id().unwrap()),
        hx(&f["extra"]["id"])
    );
    let remote_app: [u8; 32] = msg.src_app.to_vec().try_into().unwrap();
    let mut env = common::setup(&outbox, &remote_app, rate_limit);
    // The fixture locked to exactly this bridge-mint.
    let mint_c = MockApi::default()
        .addr_canonicalize(env.mint.as_str())
        .unwrap();
    assert_eq!(
        HexBinary::from(mint_c.as_slice()),
        msg.dst_app,
        "re-run the fixture script"
    );
    let block = f["block_number"].as_u64().unwrap();
    common::set_root(&mut env, block, hx(&f["state_root"]));
    let recipient = MockApi::default()
        .addr_humanize(&CanonicalAddr::from(
            hx(&f["extra"]["recipient"]).as_slice(),
        ))
        .unwrap()
        .to_string();
    Case {
        env,
        msg,
        block,
        account_proof: f["account_proof"]
            .as_array()
            .unwrap()
            .iter()
            .map(hx)
            .collect(),
        storage_proof: f["storage_proof"]
            .as_array()
            .unwrap()
            .iter()
            .map(hx)
            .collect(),
        recipient,
    }
}

fn exec(
    c: &mut Case,
    msg: &Message,
    acc: &[HexBinary],
    sto: &[HexBinary],
) -> cosmwasm_std::StdResult<cw_multi_test::AppResponse> {
    let executor = MockApi::default().addr_make("executor");
    c.env.app.execute_contract(
        executor,
        c.env.inbox.clone(),
        &inbox::msg::ExecuteMsg::Execute {
            message: msg.clone(),
            block_number: c.block,
            account_proof: acc.to_vec(),
            storage_proof: sto.to_vec(),
        },
        &[],
    )
}

fn attr(res: &cw_multi_test::AppResponse, ty: &str, key: &str) -> String {
    let ev = res.events.iter().find(|e| e.ty == ty).unwrap();
    ev.attributes
        .iter()
        .find(|a| a.key == key)
        .unwrap()
        .value
        .clone()
}

#[test]
fn proven_lock_mints_once() {
    let mut c = case(1_000_000 * E18);
    let (m, a, s) = (
        c.msg.clone(),
        c.account_proof.clone(),
        c.storage_proof.clone(),
    );
    let res = exec(&mut c, &m, &a, &s).unwrap();
    assert_eq!(
        attr(&res, "wasm-tessera_tusdc_minted", "recipient"),
        c.recipient
    );
    assert_eq!(
        attr(&res, "wasm-tessera_tusdc_minted", "amount"),
        "247500000000000000000"
    );
    assert_eq!(
        attr(&res, "wasm-tessera_tusdc_minted", "fee"),
        "2500000000000000000"
    );
    assert_eq!(
        attr(&res, "wasm-tessera_tusdc_minted", "executor"),
        MockApi::default().addr_make("executor").to_string()
    );
    let supply: Uint128 = c
        .env
        .app
        .wrap()
        .query_wasm_smart(c.env.mint.clone(), &bridge_mint::msg::QueryMsg::Supply {})
        .unwrap();
    assert_eq!(supply, Uint128::new(250_000_000_000_000_000_000));
    let executed: bool = c
        .env
        .app
        .wrap()
        .query_wasm_smart(
            c.env.inbox.clone(),
            &inbox::msg::QueryMsg::Executed {
                id: hx(&fixture()["extra"]["id"]),
            },
        )
        .unwrap();
    assert!(executed);
    // Replay is rejected.
    assert!(exec(&mut c, &m, &a, &s)
        .unwrap_err()
        .to_string()
        .contains("already executed"));
}

#[test]
fn tampered_message_or_proof_is_rejected() {
    let mut c = case(1_000_000 * E18);
    let (a, s) = (c.account_proof.clone(), c.storage_proof.clone());

    // Any change to the message changes its id, so the proven slot no longer matches.
    let mut m = c.msg.clone();
    let mut p = m.payload.to_vec();
    p[127] ^= 1;
    m.payload = p.into();
    assert!(exec(&mut c, &m, &a, &s)
        .unwrap_err()
        .to_string()
        .contains("storage proof"));

    let mut m = c.msg.clone();
    m.nonce = Uint64::new(1);
    assert!(exec(&mut c, &m, &a, &s).is_err());

    let m = c.msg.clone();
    let mut bad = s.clone();
    let mut node = bad[0].to_vec();
    node[5] ^= 1;
    bad[0] = node.into();
    assert!(exec(&mut c, &m, &a, &bad)
        .unwrap_err()
        .to_string()
        .contains("storage proof"));

    let mut bad = a.clone();
    bad.pop();
    assert!(exec(&mut c, &m, &bad, &s)
        .unwrap_err()
        .to_string()
        .contains("account proof"));

    // Wrong source domain and unknown block.
    let mut m2 = c.msg.clone();
    m2.src_domain = HexBinary::from([9u8; 32]);
    assert!(exec(&mut c, &m2, &a, &s)
        .unwrap_err()
        .to_string()
        .contains("wrong source domain"));
    c.block += 1;
    assert!(exec(&mut c, &m, &a, &s).is_err());
}

#[test]
fn rate_limit_and_pause_block_execution_until_lifted() {
    let mut c = case(100 * E18); // below the 250 tUSDC transfer
    let (m, a, s) = (
        c.msg.clone(),
        c.account_proof.clone(),
        c.storage_proof.clone(),
    );
    assert!(exec(&mut c, &m, &a, &s)
        .unwrap_err()
        .to_string()
        .contains("rate limited"));
    let owner = c.env.owner.clone();
    let mint = c.env.mint.clone();
    c.env
        .app
        .execute_contract(
            owner.clone(),
            mint.clone(),
            &bridge_mint::msg::ExecuteMsg::SetRateLimit {
                capacity: Uint128::new(1_000 * E18),
            },
            &[],
        )
        .unwrap();
    // A failed execution left nothing behind: the message is still executable.
    let guardian = c.env.guardian.clone();
    c.env
        .app
        .execute_contract(
            guardian,
            mint.clone(),
            &bridge_mint::msg::ExecuteMsg::Pause {},
            &[],
        )
        .unwrap();
    assert!(exec(&mut c, &m, &a, &s)
        .unwrap_err()
        .to_string()
        .contains("paused"));
    c.env
        .app
        .execute_contract(owner, mint, &bridge_mint::msg::ExecuteMsg::Unpause {}, &[])
        .unwrap();
    // The rate limit refills from the lowered level; wait an hour.
    c.env
        .app
        .update_block(|b| b.time = b.time.plus_seconds(3600));
    exec(&mut c, &m, &a, &s).unwrap();
}

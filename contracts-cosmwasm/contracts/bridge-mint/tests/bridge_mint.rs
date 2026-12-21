//! bridge-mint access control, burn path and safety rails.
#![allow(
    clippy::unwrap_used,
    clippy::indexing_slicing,
    clippy::arithmetic_side_effects
)]

mod common;

use bridge_mint::msg::{ConfigResponse, ExecuteMsg, QueryMsg};
use cosmwasm_std::testing::MockApi;
use cosmwasm_std::{coin, HexBinary, Uint128};
use cw_multi_test::Executor;
use tessera_types::message::domain;
use tessera_types::tusdc::Transfer;

const VAULT: [u8; 32] = {
    let mut v = [0u8; 32];
    v[31] = 0xaa;
    v
};

fn on_message(
    env: &mut common::Env2,
    sender: &str,
    src_app: [u8; 32],
    payload: Vec<u8>,
) -> cosmwasm_std::StdResult<cw_multi_test::AppResponse> {
    let sender = if sender == "inbox" {
        env.inbox.clone()
    } else {
        MockApi::default().addr_make(sender)
    };
    env.app.execute_contract(
        sender,
        env.mint.clone(),
        &ExecuteMsg::OnMessage {
            src_domain: domain(common::SEPOLIA).into(),
            src_app: HexBinary::from(src_app),
            payload: payload.into(),
            executor: MockApi::default().addr_make("executor").to_string(),
        },
        &[],
    )
}

fn payload(amount: u128, fee: u128) -> Vec<u8> {
    Transfer::new(&[5u8; 20], Uint128::new(amount), Uint128::new(fee))
        .unwrap()
        .encode()
        .to_vec()
}

#[test]
fn only_inbox_and_registered_source() {
    let mut env = common::setup(&[1u8; 20], &VAULT, u128::MAX);
    assert!(on_message(&mut env, "stranger", VAULT, payload(100, 1)).is_err());
    assert!(on_message(&mut env, "inbox", [1u8; 32], payload(100, 1))
        .unwrap_err()
        .to_string()
        .contains("unknown source"));
    let mut over_fee = Transfer::new(&[5u8; 20], Uint128::new(100), Uint128::new(1)).unwrap();
    over_fee.fee = Uint128::new(2); // 2% of 100: valid encoding, rejected by the bounds check
    assert!(
        on_message(&mut env, "inbox", VAULT, over_fee.encode().to_vec())
            .unwrap_err()
            .to_string()
            .contains("fee")
    );
    assert!(on_message(&mut env, "inbox", VAULT, vec![0u8; 10]).is_err());
    on_message(&mut env, "inbox", VAULT, payload(100, 1)).unwrap();
}

#[test]
fn burn_sends_message_and_reduces_supply() {
    let mut env = common::setup(&[1u8; 20], &VAULT, u128::MAX);
    on_message(&mut env, "inbox", VAULT, payload(1000, 0)).unwrap();
    let cfg: ConfigResponse = env
        .app
        .wrap()
        .query_wasm_smart(env.mint.clone(), &QueryMsg::Config {})
        .unwrap();
    let user = MockApi::default().addr_make("user");
    // Token Factory is a no-op in multi-test; give the user the denom directly.
    env.app
        .init_modules(|router, _, storage| {
            router
                .bank
                .init_balance(storage, &user, vec![coin(400, &cfg.denom)])
        })
        .unwrap();
    let recipient = HexBinary::from([0x70u8; 20]);
    let res = env
        .app
        .execute_contract(
            user.clone(),
            env.mint.clone(),
            &ExecuteMsg::Burn {
                recipient: recipient.clone(),
                fee: Uint128::new(4),
            },
            &[coin(400, &cfg.denom)],
        )
        .unwrap();
    let sent = res
        .events
        .iter()
        .find(|e| e.ty == "wasm-tessera_message_sent")
        .unwrap();
    let payload_hex = &sent
        .attributes
        .iter()
        .find(|a| a.key == "payload")
        .unwrap()
        .value;
    let t = Transfer::decode(&HexBinary::from_hex(payload_hex).unwrap()).unwrap();
    assert_eq!(
        (t.amount, t.fee, t.recipient_bytes()),
        (Uint128::new(400), Uint128::new(4), recipient.as_slice())
    );
    let dst = &sent
        .attributes
        .iter()
        .find(|a| a.key == "dst_app")
        .unwrap()
        .value;
    assert_eq!(dst, &HexBinary::from(VAULT).to_hex());
    let supply: Uint128 = env
        .app
        .wrap()
        .query_wasm_smart(env.mint.clone(), &QueryMsg::Supply {})
        .unwrap();
    assert_eq!(supply, Uint128::new(600));
}

#[test]
fn burn_rejects_bad_input() {
    let mut env = common::setup(&[1u8; 20], &VAULT, u128::MAX);
    on_message(&mut env, "inbox", VAULT, payload(1000, 0)).unwrap();
    let cfg: ConfigResponse = env
        .app
        .wrap()
        .query_wasm_smart(env.mint.clone(), &QueryMsg::Config {})
        .unwrap();
    let user = MockApi::default().addr_make("user");
    env.app
        .init_modules(|router, _, storage| {
            router.bank.init_balance(
                storage,
                &user,
                vec![coin(1000, &cfg.denom), coin(1000, "untrn")],
            )
        })
        .unwrap();
    let burn = |r: Vec<u8>, fee: u128| ExecuteMsg::Burn {
        recipient: r.into(),
        fee: Uint128::new(fee),
    };
    let mint = env.mint.clone();
    assert!(env
        .app
        .execute_contract(user.clone(), mint.clone(), &burn(vec![7; 20], 0), &[])
        .is_err());
    assert!(env
        .app
        .execute_contract(
            user.clone(),
            mint.clone(),
            &burn(vec![7; 20], 0),
            &[coin(10, "untrn")]
        )
        .is_err());
    assert!(env
        .app
        .execute_contract(
            user.clone(),
            mint.clone(),
            &burn(vec![7; 32], 0),
            &[coin(10, &cfg.denom)]
        )
        .is_err());
    assert!(env
        .app
        .execute_contract(
            user.clone(),
            mint.clone(),
            &burn(vec![0; 20], 0),
            &[coin(10, &cfg.denom)]
        )
        .is_err());
    assert!(env
        .app
        .execute_contract(
            user.clone(),
            mint.clone(),
            &burn(vec![7; 20], 2),
            &[coin(100, &cfg.denom)]
        )
        .is_err());
    // More than was ever minted cannot be burned through the bridge.
    env.app
        .init_modules(|router, _, storage| {
            router
                .bank
                .init_balance(storage, &user, vec![coin(5000, &cfg.denom)])
        })
        .unwrap();
    assert!(env
        .app
        .execute_contract(user, mint, &burn(vec![7; 20], 0), &[coin(5000, &cfg.denom)])
        .is_err());
}

#[test]
fn admin_paths() {
    let mut env = common::setup(&[1u8; 20], &VAULT, 500);
    let api = MockApi::default();
    let stranger = api.addr_make("stranger");
    let mint = env.mint.clone();
    for m in [
        ExecuteMsg::Pause {},
        ExecuteMsg::Unpause {},
        ExecuteMsg::SetRateLimit {
            capacity: Uint128::one(),
        },
        ExecuteMsg::SetGuardian {
            guardian: stranger.to_string(),
        },
    ] {
        assert!(env
            .app
            .execute_contract(stranger.clone(), mint.clone(), &m, &[])
            .is_err());
    }
    let owner = env.owner.clone();
    env.app
        .execute_contract(owner.clone(), mint.clone(), &ExecuteMsg::Pause {}, &[])
        .unwrap();
    assert!(on_message(&mut env, "inbox", VAULT, payload(100, 0)).is_err());
    env.app
        .execute_contract(owner.clone(), mint.clone(), &ExecuteMsg::Unpause {}, &[])
        .unwrap();
    let avail: Uint128 = env
        .app
        .wrap()
        .query_wasm_smart(mint.clone(), &QueryMsg::RateLimitAvailable {})
        .unwrap();
    assert_eq!(avail, Uint128::new(500));
    env.app
        .execute_contract(
            owner.clone(),
            mint.clone(),
            &ExecuteMsg::SetGuardian {
                guardian: stranger.to_string(),
            },
            &[],
        )
        .unwrap();
    env.app
        .execute_contract(stranger.clone(), mint.clone(), &ExecuteMsg::Pause {}, &[])
        .unwrap();
    let new_owner = api.addr_make("new-owner");
    env.app
        .execute_contract(
            owner,
            mint.clone(),
            &ExecuteMsg::ProposeOwner {
                owner: new_owner.to_string(),
            },
            &[],
        )
        .unwrap();
    assert!(env
        .app
        .execute_contract(stranger, mint.clone(), &ExecuteMsg::AcceptOwner {}, &[])
        .is_err());
    env.app
        .execute_contract(
            new_owner.clone(),
            mint.clone(),
            &ExecuteMsg::AcceptOwner {},
            &[],
        )
        .unwrap();
    env.app
        .execute_contract(new_owner, mint.clone(), &ExecuteMsg::Unpause {}, &[])
        .unwrap();
    let cfg: ConfigResponse = env
        .app
        .wrap()
        .query_wasm_smart(mint, &QueryMsg::Config {})
        .unwrap();
    assert!(!cfg.paused);
    assert!(cfg.denom.ends_with("/tusdc"));
}

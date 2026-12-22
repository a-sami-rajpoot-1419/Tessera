//! The light client against real Sepolia data (`fixtures/sepolia.json`, recorded by
//! `tools/fixturegen ethlc`): a bootstrap in period P, the period-P update (learns the
//! next committee), the period-P+1 update (rotates), the latest finality update, two
//! execution headers, and an eth_getProof checked against the proven state root.

#![allow(
    // Test code indexes fixture JSON and fails loudly on a missing field.
    clippy::indexing_slicing,
    clippy::arithmetic_side_effects
)]

use cosmwasm_std::{Addr, Empty, HexBinary, Timestamp, Uint64};
use cw_multi_test::{App, AppResponse, Contract, ContractWrapper, Executor, IntoBech32};
use eth_light_client::msg::{
    ExecuteMsg, ExecutionBlock, Fork, InstantiateMsg, LightClientBootstrap, LightClientUpdate,
    QueryMsg, StoreResponse,
};
use serde_json::Value;
use tessera_types::interfaces::{EthLightClientQueryMsg, StateRootResponse};

const FIXTURE: &str = include_str!("fixtures/sepolia.json");

fn contract() -> Box<dyn Contract<Empty>> {
    Box::new(ContractWrapper::new(
        eth_light_client::execute,
        eth_light_client::instantiate,
        eth_light_client::query,
    ))
}

/// Beacon API JSON uses `0x` hex; HexBinary does not.
fn strip(v: Value) -> Value {
    match v {
        Value::String(s) => Value::String(s.strip_prefix("0x").map(str::to_owned).unwrap_or(s)),
        Value::Array(a) => Value::Array(a.into_iter().map(strip).collect()),
        Value::Object(o) => Value::Object(o.into_iter().map(|(k, v)| (k, strip(v))).collect()),
        other => other,
    }
}

struct Fx {
    raw: Value,
}

impl Fx {
    fn load() -> Self {
        Self {
            raw: strip(serde_json::from_str(FIXTURE).expect("fixture")),
        }
    }
    fn s(&self, path: &[&str]) -> String {
        let mut v = &self.raw;
        for p in path {
            v = &v[*p];
        }
        v.as_str().expect("string").to_owned()
    }
    fn genesis_time(&self) -> u64 {
        self.s(&["genesis", "data", "genesis_time"])
            .parse()
            .expect("u64")
    }
    fn bootstrap(&self) -> LightClientBootstrap {
        serde_json::from_value(self.raw["bootstrap"]["data"].clone()).expect("bootstrap")
    }
    fn update(&self, i: usize) -> LightClientUpdate {
        let v = if i < 2 {
            self.raw["updates"][i]["data"].clone()
        } else {
            self.raw["finality_update"]["data"].clone()
        };
        serde_json::from_value(v).expect("update")
    }
    fn instantiate_msg(&self, owner: &Addr) -> InstantiateMsg {
        let forks = self.raw["fork_schedule"]["data"]
            .as_array()
            .expect("forks")
            .iter()
            .map(|f| Fork {
                epoch: Uint64::new(f["epoch"].as_str().expect("epoch").parse().expect("u64")),
                version: HexBinary::from_hex(f["current_version"].as_str().expect("v"))
                    .expect("hex"),
            })
            .collect();
        InstantiateMsg {
            owner: owner.to_string(),
            genesis_validators_root: hex(&self.s(&["genesis", "data", "genesis_validators_root"])),
            genesis_time: Uint64::new(self.genesis_time()),
            fork_schedule: forks,
            trusted_block_root: hex(&self.s(&["bootstrap_root"])),
            bootstrap: self.bootstrap(),
        }
    }
    /// Block time just after the latest update's signature slot.
    fn now(&self) -> Timestamp {
        let slot: u64 = self.update(2).signature_slot.u64();
        Timestamp::from_seconds(self.genesis_time() + (slot + 1) * 12)
    }
}

fn hex(s: &str) -> HexBinary {
    HexBinary::from_hex(s).expect("hex")
}

struct Env {
    app: App,
    lc: Addr,
    owner: Addr,
    relayer: Addr,
    fx: Fx,
}

fn setup_with(edit: impl FnOnce(&mut InstantiateMsg)) -> Result<Env, String> {
    let fx = Fx::load();
    let mut app = App::default();
    app.update_block(|b| b.time = fx.now());
    let owner = "owner".into_bech32();
    let relayer = "relayer".into_bech32();
    let code = app.store_code(contract());
    let mut msg = fx.instantiate_msg(&owner);
    edit(&mut msg);
    let lc = app
        .instantiate_contract(code, owner.clone(), &msg, &[], "eth-lc", None)
        .map_err(|e| e.to_string())?;
    Ok(Env {
        app,
        lc,
        owner,
        relayer,
        fx,
    })
}

fn setup() -> Env {
    setup_with(|_| {}).expect("instantiate")
}

impl Env {
    fn update(&mut self, u: LightClientUpdate) -> Result<AppResponse, String> {
        self.app
            .execute_contract(
                self.relayer.clone(),
                self.lc.clone(),
                &ExecuteMsg::Update {
                    update: Box::new(u),
                },
                &[],
            )
            .map_err(|e| e.to_string())
    }
    fn prove(&mut self, slot: &str, rlp: HexBinary) -> Result<AppResponse, String> {
        self.app
            .execute_contract(
                self.relayer.clone(),
                self.lc.clone(),
                &ExecuteMsg::ProveExecutionHeader {
                    slot: Uint64::new(slot.parse().expect("slot")),
                    rlp_header: rlp,
                },
                &[],
            )
            .map_err(|e| e.to_string())
    }
    fn store(&self) -> StoreResponse {
        self.app
            .wrap()
            .query_wasm_smart(&self.lc, &QueryMsg::Store {})
            .expect("store")
    }
    fn apply_all(&mut self) {
        for i in 0..3 {
            let u = self.fx.update(i);
            self.update(u).expect("update");
        }
    }
}

fn expect_err(r: Result<AppResponse, String>, needle: &str) {
    let e = r.expect_err("must fail");
    assert!(
        e.contains(needle),
        "error {e:?} does not contain {needle:?}"
    );
}

#[test]
fn real_sepolia_updates_rotate_committees_and_prove_state() {
    let mut env = setup();
    let p = env.fx.raw["period"].as_u64().expect("period");
    let s0 = env.store();
    assert_eq!(s0.period.u64(), p);
    assert_eq!(s0.next_sync_committee_root, None);
    assert_eq!(
        s0.finalized.beacon_root,
        hex(&env.fx.s(&["bootstrap_root"]))
    );

    // Period P update: signed by the bootstrap committee, teaches the next committee.
    let u0 = env.fx.update(0);
    let r = env.update(u0).expect("period P update");
    assert!(r.events.iter().any(|e| e
        .attributes
        .iter()
        .any(|a| a.key == "rotated" && a.value == "false")));
    let s1 = env.store();
    assert!(s1.next_sync_committee_root.is_some());
    assert_eq!(
        s1.current_sync_committee_root,
        s0.current_sync_committee_root
    );

    // Period P+1 update: signed by the committee learned above; rotates.
    let u1 = env.fx.update(1);
    let fin1 = u1.finalized_header.beacon.slot;
    env.update(u1).expect("period P+1 update");
    let s2 = env.store();
    assert_eq!(s2.period.u64(), p + 1);
    assert_eq!(
        Some(s2.current_sync_committee_root.clone()),
        s1.next_sync_committee_root
    );
    assert_eq!(s2.finalized.slot, fin1);

    // Latest finality update (no next committee), signed by the rotated committee.
    let u2 = env.fx.update(2);
    let fin2 = u2.finalized_header.beacon.slot;
    env.update(u2).expect("finality update");
    assert_eq!(env.store().finalized.slot, fin2);

    // Execution headers finalized by the last two updates.
    for e in env.fx.raw["execution"]
        .as_array()
        .expect("execution")
        .clone()
    {
        let slot = e["slot"].as_str().expect("slot");
        env.prove(slot, hex(e["rlp_header"].as_str().expect("rlp")))
            .expect("prove header");
        let n = e["block_number"].as_u64().expect("number");
        let b: ExecutionBlock = env
            .app
            .wrap()
            .query_wasm_smart(&env.lc, &QueryMsg::ExecutionBlock { block_number: n })
            .expect("block");
        assert_eq!(b.state_root, hex(e["state_root"].as_str().expect("root")));
        assert_eq!(b.block_hash, hex(e["block_hash"].as_str().expect("hash")));
        assert_eq!(b.timestamp, e["timestamp"].as_u64().expect("ts"));
        // Proving again is idempotent.
        let again = env
            .prove(slot, hex(e["rlp_header"].as_str().expect("rlp")))
            .expect("again");
        assert!(again
            .events
            .iter()
            .any(|ev| ev.attributes.iter().any(|a| a.key == "already_proven")));
    }

    // The inbox's own query type reaches the light client, and a real eth_getProof
    // verifies against the state root it returns.
    let sp = env.fx.raw["storage_proof"].clone();
    let n = sp["block_number"].as_u64().expect("number");
    let StateRootResponse { state_root } = env
        .app
        .wrap()
        .query_wasm_smart(
            &env.lc,
            &EthLightClientQueryMsg::StateRoot { block_number: n },
        )
        .expect("state root");
    let state_root: [u8; 32] = state_root.as_slice().try_into().expect("32 bytes");
    let nodes = |k: &str| -> Vec<Vec<u8>> {
        sp[k]
            .as_array()
            .expect("proof")
            .iter()
            .map(|n| hex(n.as_str().expect("node")).to_vec())
            .collect()
    };
    let address = hex(sp["address"].as_str().expect("address"));
    let storage_root = mpt::verify_account_storage_root(
        &state_root,
        &address.as_slice().try_into().expect("20 bytes"),
        &nodes("account_proof"),
    )
    .expect("account proof");
    let slot = hex(sp["slot"].as_str().expect("slot"));
    let value = mpt::verify_storage(
        &storage_root,
        &slot.as_slice().try_into().expect("32 bytes"),
        &nodes("storage_proof"),
    )
    .expect("storage proof");
    assert_eq!(
        HexBinary::from(value),
        hex(sp["value"].as_str().expect("value"))
    );
}

#[test]
fn instantiate_rejects_untrusted_or_inconsistent_bootstraps() {
    let e = setup_with(|m| m.trusted_block_root = HexBinary::from([0u8; 32]))
        .err()
        .expect("fail");
    assert!(e.contains("trusted block root"), "{e}");

    let e = setup_with(|m| {
        let b = &mut m.bootstrap.current_sync_committee_branch[3];
        *b = HexBinary::from([9u8; 32]);
    })
    .err()
    .expect("fail");
    assert!(e.contains("current sync committee branch"), "{e}");

    let e =
        setup_with(|m| m.bootstrap.current_sync_committee.pubkeys[7] = HexBinary::from([1u8; 48]))
            .err()
            .expect("fail");
    assert!(e.contains("current sync committee branch"), "{e}");

    let e = setup_with(|m| m.bootstrap.header.execution_block_hash = HexBinary::from([1u8; 32]))
        .err()
        .expect("fail");
    assert!(e.contains("execution branch"), "{e}");

    let e = setup_with(|m| m.fork_schedule.reverse())
        .err()
        .expect("fail");
    assert!(e.contains("fork epochs must increase"), "{e}");

    let e = setup_with(|m| {
        m.fork_schedule.push(Fork {
            epoch: Uint64::new(u64::MAX),
            version: HexBinary::from([1u8; 4]),
        })
    })
    .err()
    .expect("fail");
    assert!(e.contains("last scheduled fork"), "{e}");

    let e = setup_with(|m| {
        m.bootstrap
            .current_sync_committee
            .pubkeys
            .pop()
            .map(|_| ())
            .unwrap_or(())
    })
    .err()
    .expect("fail");
    assert!(e.contains("512 public keys"), "{e}");
}

#[test]
fn signature_and_participation_are_enforced() {
    let mut env = setup();
    let base = env.fx.update(0);

    // Below 2/3 participation.
    let mut u = base.clone();
    let mut bits = u.sync_aggregate.sync_committee_bits.to_vec();
    for b in bits.iter_mut().take(22) {
        *b = 0;
    }
    u.sync_aggregate.sync_committee_bits = bits.into();
    expect_err(env.update(u), "participants");

    // One signer removed: the aggregate no longer matches the signature.
    let mut u = base.clone();
    let mut bits = u.sync_aggregate.sync_committee_bits.to_vec();
    let i = bits.iter().position(|b| *b != 0).expect("a signer");
    bits[i] &= bits[i] - 1;
    u.sync_aggregate.sync_committee_bits = bits.into();
    expect_err(env.update(u), "invalid sync committee signature");

    // A different (valid-length) signature.
    let mut u = base.clone();
    u.sync_aggregate.sync_committee_signature =
        env.fx.update(1).sync_aggregate.sync_committee_signature;
    expect_err(env.update(u), "invalid sync committee signature");

    // A signed field changed: the attested header's proposer.
    let mut u = base.clone();
    u.attested_header.beacon.proposer_index =
        Uint64::new(u.attested_header.beacon.proposer_index.u64() + 1);
    expect_err(env.update(u), "invalid sync committee signature");

    // Wrong lengths.
    let mut u = base.clone();
    u.sync_aggregate.sync_committee_bits = HexBinary::from([0xffu8; 63]);
    expect_err(env.update(u), "64 bytes");
    let mut u = base;
    u.sync_aggregate.sync_committee_signature = HexBinary::from([0u8; 95]);
    expect_err(env.update(u), "96 bytes");

    // The honest update still applies afterwards.
    let u = env.fx.update(0);
    env.update(u).expect("honest update");
}

#[test]
fn wrong_fork_version_breaks_the_signature_domain() {
    let mut env = setup_with(|m| {
        let last = m.fork_schedule.len() - 1;
        m.fork_schedule[last].version = HexBinary::from([0x90, 0, 0, 0x77]);
    })
    .expect("instantiate");
    let u = env.fx.update(0);
    expect_err(env.update(u), "invalid sync committee signature");
}

#[test]
fn branches_are_checked() {
    let mut env = setup();
    let base = env.fx.update(0);

    let mut u = base.clone();
    u.finality_branch[0] = HexBinary::from([1u8; 32]);
    expect_err(env.update(u), "finality branch");

    let mut u = base.clone();
    u.finalized_header.beacon.body_root = HexBinary::from([1u8; 32]);
    expect_err(env.update(u), "execution branch");

    let mut u = base.clone();
    u.attested_header.execution_block_hash = HexBinary::from([1u8; 32]);
    expect_err(env.update(u), "execution branch");

    let mut u = base.clone();
    if let Some(c) = u.next_sync_committee.as_mut() {
        c.pubkeys[0] = HexBinary::from([2u8; 48]);
    }
    expect_err(env.update(u), "next sync committee branch");

    let mut u = base.clone();
    u.next_sync_committee_branch = None;
    expect_err(env.update(u), "go together");

    let mut u = base;
    u.finality_branch.pop();
    expect_err(env.update(u), "finality branch");
}

#[test]
fn updates_must_advance_and_follow_the_known_committees() {
    let mut env = setup();
    // The P+1 update is signed by a committee the client does not know yet.
    let u1 = env.fx.update(1);
    expect_err(env.update(u1), "signature period");

    let u0 = env.fx.update(0);
    env.update(u0.clone()).expect("period P");
    // Replay: no new committee, no newer finalized header.
    expect_err(env.update(u0), "does not advance");

    // Finality update before the rotation: its finalized header is in P+1, signed by the
    // known next committee, so it rotates without teaching a new next committee.
    let u2 = env.fx.update(2);
    env.update(u2).expect("finality update rotates");
    let s = env.store();
    assert_eq!(s.next_sync_committee_root, None);
    // The P+1 sync-committee update has an older finalized header, but it can still
    // teach the next committee (consensus-specs `update_has_next_sync_committee`).
    let u1 = env.fx.update(1);
    env.update(u1.clone()).expect("teaches next committee");
    let after = env.store();
    assert!(after.next_sync_committee_root.is_some());
    assert_eq!(after.finalized.slot, s.finalized.slot);
    // And only once.
    expect_err(env.update(u1), "does not advance");
}

#[test]
fn future_signature_slot_is_rejected() {
    let mut env = setup();
    let u = env.fx.update(0);
    let sig = u.signature_slot.u64();
    let g = env.fx.genesis_time();
    env.app
        .update_block(|b| b.time = Timestamp::from_seconds(g + sig * 12 - 1));
    expect_err(env.update(u), "slots out of order");
}

#[test]
fn execution_headers_must_match_a_finalized_hash() {
    let mut env = setup();
    env.apply_all();
    let e = env.fx.raw["execution"][1].clone();
    let slot = e["slot"].as_str().expect("slot").to_owned();
    let rlp = hex(e["rlp_header"].as_str().expect("rlp"));

    let mut tampered = rlp.to_vec();
    let last = tampered.len() - 1;
    tampered[last] ^= 1;
    expect_err(env.prove(&slot, tampered.into()), "does not hash");
    expect_err(env.prove("1", rlp.clone()), "no finalized header");
    // A header finalized at another slot.
    let other = env.fx.raw["execution"][0]["slot"]
        .as_str()
        .expect("slot")
        .to_owned();
    expect_err(env.prove(&other, rlp), "does not hash");

    let n = e["block_number"].as_u64().expect("n");
    let r: Result<StateRootResponse, _> = env
        .app
        .wrap()
        .query_wasm_smart(&env.lc, &QueryMsg::StateRoot { block_number: n });
    assert!(r.is_err(), "unproven block must have no state root");
}

#[test]
fn fork_schedule_is_owner_only_and_future_only() {
    let mut env = setup();
    let now_epoch = env.fx.update(2).signature_slot.u64() / 32;
    let add = |epoch: u64| ExecuteMsg::AddFork {
        fork: Fork {
            epoch: Uint64::new(epoch),
            version: HexBinary::from([0x90, 0, 0, 0x77]),
        },
    };
    let e = env
        .app
        .execute_contract(
            env.relayer.clone(),
            env.lc.clone(),
            &add(now_epoch + 10),
            &[],
        )
        .expect_err("not owner");
    assert!(e.to_string().contains("unauthorized"));
    let e = env
        .app
        .execute_contract(env.owner.clone(), env.lc.clone(), &add(now_epoch), &[])
        .expect_err("past");
    assert!(e.to_string().contains("future epoch"));
    env.app
        .execute_contract(env.owner.clone(), env.lc.clone(), &add(now_epoch + 10), &[])
        .expect("future fork");
    // Updates before the new fork still verify with the current version.
    env.apply_all();

    // Two-step ownership.
    let next = "next".into_bech32();
    env.app
        .execute_contract(
            env.owner.clone(),
            env.lc.clone(),
            &ExecuteMsg::ProposeOwner {
                owner: next.to_string(),
            },
            &[],
        )
        .expect("propose");
    env.app
        .execute_contract(
            env.relayer.clone(),
            env.lc.clone(),
            &ExecuteMsg::AcceptOwner {},
            &[],
        )
        .expect_err("only the proposed owner accepts");
    env.app
        .execute_contract(
            next.clone(),
            env.lc.clone(),
            &ExecuteMsg::AcceptOwner {},
            &[],
        )
        .expect("accept");
    let cfg: eth_light_client::msg::ConfigResponse = env
        .app
        .wrap()
        .query_wasm_smart(&env.lc, &QueryMsg::Config {})
        .expect("config");
    assert_eq!(cfg.owner, next.to_string());
}

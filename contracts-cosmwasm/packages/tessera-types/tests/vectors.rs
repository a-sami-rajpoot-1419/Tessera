//! The Rust implementation reproduces test-vectors/messages.json, generated
//! independently with go-ethereum (tools/fixturegen vectors). Solidity checks
//! the same file.
#![allow(
    clippy::unwrap_used,
    clippy::indexing_slicing,
    clippy::arithmetic_side_effects,
    clippy::cast_possible_truncation
)]

use cosmwasm_std::{HexBinary, Uint128, Uint64};
use serde_json::Value;
use tessera_types::commitment::*;
use tessera_types::message::{domain, Message};
use tessera_types::tusdc::Transfer;

fn vectors() -> Value {
    let raw = std::fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../test-vectors/messages.json"
    ))
    .unwrap();
    serde_json::from_str(&raw).unwrap()
}

fn hex(v: &Value) -> Vec<u8> {
    let s = v.as_str().unwrap();
    HexBinary::from_hex(s.trim_start_matches("0x"))
        .unwrap()
        .to_vec()
}

#[test]
fn domains() {
    let v = vectors();
    for d in v["domains"].as_array().unwrap() {
        assert_eq!(
            domain(d["caip2"].as_str().unwrap()).to_vec(),
            hex(&d["domain"])
        );
    }
}

#[test]
fn storage_base() {
    assert_eq!(
        SEPOLIA_OUTBOX_STORAGE_BASE.to_vec(),
        hex(&vectors()["outbox_storage_base"])
    );
}

#[test]
fn messages() {
    let v = vectors();
    let outbox = hex(&v["neutron_outbox"]);
    for c in v["messages"].as_array().unwrap() {
        let m = &c["message"];
        let msg = Message {
            version: m["version"].as_u64().unwrap() as u8,
            src_domain: hex(&m["src_domain"]).into(),
            src_app: hex(&m["src_app"]).into(),
            nonce: Uint64::new(m["nonce"].as_str().unwrap().parse().unwrap()),
            dst_domain: hex(&m["dst_domain"]).into(),
            dst_app: hex(&m["dst_app"]).into(),
            payload: hex(&m["payload"]).into(),
        };
        assert_eq!(
            msg.preimage().unwrap().to_vec(),
            hex(&c["preimage"]),
            "{}",
            c["name"]
        );
        let id = msg.message_id().unwrap();
        assert_eq!(id.to_vec(), hex(&c["id"]));
        assert_eq!(sepolia_slot(&id).to_vec(), hex(&c["sepolia_slot"]));
        assert_eq!(
            sepolia_storage_trie_key(&id).to_vec(),
            hex(&c["sepolia_storage_trie_key"])
        );
        let store = neutron_store_key(&id);
        assert_eq!(store.to_vec(), hex(&c["neutron_store_key"]));
        let mut iavl = vec![0x03];
        iavl.extend_from_slice(&outbox);
        iavl.extend_from_slice(&store);
        assert_eq!(iavl, hex(&c["neutron_iavl_key"]));
    }
}

#[test]
fn payloads() {
    for c in vectors()["payloads"].as_array().unwrap() {
        let encoded = hex(&c["payload"]);
        let t = Transfer::decode(&encoded).unwrap();
        assert_eq!(
            t.recipient_length as u64,
            c["recipient_length"].as_u64().unwrap()
        );
        assert_eq!(t.recipient.to_vec(), hex(&c["recipient"]));
        assert_eq!(
            t.amount,
            Uint128::new(c["amount"].as_str().unwrap().parse().unwrap())
        );
        assert_eq!(
            t.fee,
            Uint128::new(c["fee"].as_str().unwrap().parse().unwrap())
        );
        assert_eq!(t.encode().to_vec(), encoded);
        t.check_bounds().unwrap();
        assert_eq!(
            Transfer::new(t.recipient_bytes(), t.amount, t.fee).unwrap(),
            t
        );
    }
}

#[test]
fn payload_rejects() {
    let good = Transfer::new(&[7u8; 20], Uint128::new(1000), Uint128::new(10)).unwrap();
    let mut b = good.encode();
    b[30] = 1; // recipientLength wider than uint8
    assert!(Transfer::decode(&b).is_err());
    let mut b = good.encode();
    b[79] = 1; // amount above 2^128 - 1
    assert!(Transfer::decode(&b).is_err());
    assert!(Transfer::decode(&good.encode()[..127]).is_err());
    assert!(Transfer::new(&[7u8; 20], Uint128::new(1000), Uint128::new(11)).is_err());
    assert!(Transfer::new(&[7u8; 20], Uint128::zero(), Uint128::zero()).is_err());
    assert!(Transfer::new(&[0u8; 20], Uint128::new(1), Uint128::zero()).is_err());
    assert!(Transfer::new(&[7u8; 21], Uint128::new(1), Uint128::zero()).is_err());
    let mut t = good.clone();
    t.recipient[25] = 1; // 20-byte recipient with non-zero padding
    assert!(t.check_bounds().is_err());
}

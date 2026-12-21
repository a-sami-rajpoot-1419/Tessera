//! MPT verification against go-ethereum-generated proofs (synthetic trie with
//! embedded nodes) and a live Sepolia eth_getProof response.
#![allow(
    clippy::unwrap_used,
    clippy::indexing_slicing,
    clippy::arithmetic_side_effects,
    clippy::cast_possible_truncation
)]

use mpt::{rlp, verify_account_storage_root, verify_proof, verify_storage, Error};
use serde_json::Value;

fn load(name: &str) -> Value {
    let p = format!("{}/tests/fixtures/{name}", env!("CARGO_MANIFEST_DIR"));
    serde_json::from_str(&std::fs::read_to_string(p).unwrap()).unwrap()
}

fn hex(v: &Value) -> Vec<u8> {
    let s = v.as_str().unwrap().trim_start_matches("0x");
    let s = if s.len() % 2 == 1 {
        format!("0{s}")
    } else {
        s.to_string()
    };
    (0..s.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&s[i..i + 2], 16).unwrap())
        .collect()
}

fn b32(v: &Value) -> [u8; 32] {
    hex(v).try_into().unwrap()
}

fn proof(v: &Value) -> Vec<Vec<u8>> {
    v.as_array().unwrap().iter().map(hex).collect()
}

#[test]
fn synthetic_trie_all_keys() {
    let f = load("synthetic.json");
    let root = b32(&f["root"]);
    let cases = f["cases"].as_array().unwrap();
    assert!(cases.len() > 40);
    for c in cases {
        let got = verify_proof(&root, &hex(&c["key"]), &proof(&c["proof"]));
        assert_eq!(got, Ok(hex(&c["value"])), "{}", c["name"]);
    }
}

#[test]
fn synthetic_trie_contains_embedded_nodes() {
    // The embedded leaves are not separate proof nodes: the proof ends at a
    // node that holds them inline. Their proofs are shorter than the path.
    let f = load("synthetic.json");
    let c = &f["cases"][0];
    assert_eq!(c["name"], "embedded_leaf_a");
    let last = proof(&c["proof"]).pop().unwrap();
    let items = rlp::decode(&last).unwrap().list().unwrap();
    assert!(
        items.iter().any(|i| matches!(i, rlp::Item::List { .. })),
        "no embedded node"
    );
}

#[test]
fn absent_key_is_an_error() {
    let f = load("synthetic.json");
    let a = &f["absent"];
    assert_eq!(
        verify_proof(&b32(&f["root"]), &hex(&a["key"]), &proof(&a["proof"])),
        Err(Error::NotFound)
    );
}

#[test]
fn wrong_root_key_and_tampering() {
    let f = load("synthetic.json");
    let root = b32(&f["root"]);
    let c = &f["cases"][10];
    let key = hex(&c["key"]);
    let p = proof(&c["proof"]);

    let mut bad_root = root;
    bad_root[0] ^= 1;
    assert_eq!(
        verify_proof(&bad_root, &key, &p),
        Err(Error::HashMismatch(0))
    );

    let mut other = key.clone();
    other[31] ^= 1;
    assert!(verify_proof(&root, &other, &p).is_err());

    for i in 0..p.len() {
        let mut t = p.clone();
        let mid = t[i].len() / 2;
        t[i][mid] ^= 1;
        assert_eq!(
            verify_proof(&root, &key, &t),
            Err(Error::HashMismatch(i)),
            "node {i}"
        );
    }

    let mut short = p.clone();
    short.pop();
    assert_eq!(verify_proof(&root, &key, &short), Err(Error::Incomplete));

    let mut long = p.clone();
    long.push(vec![0xc0]);
    assert_eq!(verify_proof(&root, &key, &long), Err(Error::ExtraNodes));

    assert_eq!(verify_proof(&root, &key, &[]), Err(Error::Incomplete));
}

#[test]
fn live_sepolia_account_and_storage() {
    let f = load("sepolia-weth-slot0.json");
    let addr: [u8; 20] = hex(&f["address"]).try_into().unwrap();
    let storage_root =
        verify_account_storage_root(&b32(&f["state_root"]), &addr, &proof(&f["account_proof"]))
            .unwrap();
    assert_eq!(storage_root, b32(&f["storage_hash"]));
    let value =
        verify_storage(&storage_root, &b32(&f["slot"]), &proof(&f["storage_proof"])).unwrap();
    assert_eq!(value, hex(&f["value"]));

    // The storage proof does not verify against the state root, nor the account
    // proof for another address.
    assert!(verify_storage(
        &b32(&f["state_root"]),
        &b32(&f["slot"]),
        &proof(&f["storage_proof"])
    )
    .is_err());
    let mut other = addr;
    other[0] ^= 1;
    assert!(verify_account_storage_root(
        &b32(&f["state_root"]),
        &other,
        &proof(&f["account_proof"])
    )
    .is_err());
}

#[test]
fn rlp_rejects_non_canonical() {
    assert!(rlp::decode(&[0x81, 0x05]).is_err()); // single byte < 0x80 wrapped
    assert!(rlp::decode(&[0xb8, 0x01, 0xff]).is_err()); // long form for a short string
    assert!(rlp::decode(&[0xb9, 0x00, 0x38]).is_err()); // leading zero in the length
    assert!(rlp::decode(&[0x83, 0x01]).is_err()); // truncated
    assert!(rlp::decode(&[0x01, 0x02]).is_err()); // trailing bytes
    assert!(rlp::decode(&[]).is_err());
    assert_eq!(rlp::decode(&[0x80]).unwrap().bytes().unwrap(), &[] as &[u8]);
    assert_eq!(rlp::decode(&[0xc0]).unwrap().list().unwrap().len(), 0);
    let mut long = vec![0xb8, 56];
    long.extend([7u8; 56]);
    assert_eq!(rlp::decode(&long).unwrap().bytes().unwrap().len(), 56);
}

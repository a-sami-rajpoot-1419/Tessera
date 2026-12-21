//! Token Factory messages, protobuf-encoded by hand (three small messages; no
//! codegen dependency). Type URLs and field numbers follow Neutron v11's
//! `osmosis.tokenfactory.v1beta1` protos; the devnet e2e test exercises them
//! against a real chain.

use cosmwasm_std::{AnyMsg, Binary, CosmosMsg};

const CREATE_DENOM: &str = "/osmosis.tokenfactory.v1beta1.MsgCreateDenom";
const MINT: &str = "/osmosis.tokenfactory.v1beta1.MsgMint";
const BURN: &str = "/osmosis.tokenfactory.v1beta1.MsgBurn";

fn varint(mut v: u64, out: &mut Vec<u8>) {
    while v >= 0x80 {
        out.push(low7(v) | 0x80);
        v >>= 7;
    }
    out.push(low7(v));
}

fn low7(v: u64) -> u8 {
    // Masked to 7 bits, so the conversion cannot fail.
    u8::try_from(v & 0x7f).unwrap_or(0)
}

/// A length-delimited field (wire type 2). Empty values are omitted, as proto3 does.
fn bytes_field(field: u8, value: &[u8], out: &mut Vec<u8>) {
    if value.is_empty() {
        return;
    }
    out.push((field << 3) | 2);
    varint(value.len() as u64, out);
    out.extend_from_slice(value);
}

/// cosmos.base.v1beta1.Coin { denom = 1; amount = 2 (decimal string) }.
fn coin(denom: &str, amount: u128) -> Vec<u8> {
    let mut c = Vec::new();
    bytes_field(1, denom.as_bytes(), &mut c);
    bytes_field(2, amount.to_string().as_bytes(), &mut c);
    c
}

fn any(type_url: &str, value: Vec<u8>) -> CosmosMsg {
    CosmosMsg::Any(AnyMsg {
        type_url: type_url.to_string(),
        value: Binary::from(value),
    })
}

/// MsgCreateDenom { sender = 1; subdenom = 2 }.
pub fn create_denom(sender: &str, subdenom: &str) -> CosmosMsg {
    let mut v = Vec::new();
    bytes_field(1, sender.as_bytes(), &mut v);
    bytes_field(2, subdenom.as_bytes(), &mut v);
    any(CREATE_DENOM, v)
}

/// MsgMint { sender = 1; amount = 2; mint_to_address = 3 }.
pub fn mint(sender: &str, denom: &str, amount: u128, to: &str) -> CosmosMsg {
    let mut v = Vec::new();
    bytes_field(1, sender.as_bytes(), &mut v);
    bytes_field(2, &coin(denom, amount), &mut v);
    bytes_field(3, to.as_bytes(), &mut v);
    any(MINT, v)
}

/// MsgBurn { sender = 1; amount = 2; burn_from_address = 3 }.
pub fn burn(sender: &str, denom: &str, amount: u128) -> CosmosMsg {
    let mut v = Vec::new();
    bytes_field(1, sender.as_bytes(), &mut v);
    bytes_field(2, &coin(denom, amount), &mut v);
    bytes_field(3, sender.as_bytes(), &mut v);
    any(BURN, v)
}

#[cfg(test)]
#[allow(clippy::unwrap_used, clippy::indexing_slicing)]
mod tests {
    use super::*;

    fn value(m: CosmosMsg) -> (String, Vec<u8>) {
        match m {
            CosmosMsg::Any(a) => (a.type_url, a.value.to_vec()),
            _ => unreachable!(),
        }
    }

    #[test]
    fn create_denom_bytes() {
        let (url, v) = value(create_denom("ab", "tusdc"));
        assert_eq!(url, CREATE_DENOM);
        assert_eq!(v, b"\x0a\x02ab\x12\x05tusdc");
    }

    #[test]
    fn mint_bytes() {
        let (_, v) = value(mint("s", "d", 1000, "to"));
        // sender, Coin{denom "d", amount "1000"}, mint_to_address
        assert_eq!(v, b"\x0a\x01s\x12\x09\x0a\x01d\x12\x041000\x1a\x02to");
    }

    #[test]
    fn varint_multi_byte() {
        let mut out = Vec::new();
        varint(300, &mut out);
        assert_eq!(out, vec![0xac, 0x02]);
        let long = "x".repeat(200);
        let (_, v) = value(create_denom(&long, "t"));
        assert_eq!(&v[..3], &[0x0a, 0xc8, 0x01]);
    }
}

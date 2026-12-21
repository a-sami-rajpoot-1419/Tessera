#![allow(clippy::unwrap_used)]
mod common;
use cosmwasm_std::Api;

/// Prints the bridge-mint address the shared setup produces; the anvil
/// fixture script locks tUSDC to exactly this destination app.
#[test]
fn print_bridge_mint_address() {
    let env = common::setup(&[0u8; 20], &[0u8; 32], 1);
    let c = cosmwasm_std::testing::MockApi::default()
        .addr_canonicalize(env.mint.as_str())
        .unwrap();
    println!(
        "BRIDGE_MINT_CANONICAL=0x{}",
        cosmwasm_std::HexBinary::from(c.as_slice()).to_hex()
    );
}

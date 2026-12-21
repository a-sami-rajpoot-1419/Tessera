// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { IERC20 } from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import { TUSDC } from "../../src/TUSDC.sol";
import { TesseraOutbox } from "../../src/TesseraOutbox.sol";
import { BridgeVault } from "../../src/BridgeVault.sol";
import { TusdcPayload } from "../../src/libraries/TusdcPayload.sol";

/// @notice Stateful fuzzing harness for echidna and medusa (no cheatcodes).
/// The harness is the vault's owner, guardian and inbox, and also its user:
/// it claims from the faucet, locks, and releases as if messages were proven.
/// Fuzzers advance time between calls, which refills the faucet and the bucket.
contract VaultFuzz {
    bytes32 internal constant REMOTE = keccak256("cosmos:tessera-local-1");
    bytes32 internal constant MINT = bytes32(uint256(0xb17d6e));
    uint128 internal constant CAP = 1000e18;

    TUSDC internal token;
    BridgeVault internal vault;
    uint256 internal locked;
    uint256 internal released;
    address internal constant OTHER = address(0x10000);

    constructor() {
        token = new TUSDC();
        TesseraOutbox outbox = new TesseraOutbox(keccak256("eip155:31337"), address(this));
        vault = new BridgeVault(
            IERC20(address(token)), outbox, address(this), REMOTE, address(this), address(this), CAP
        );
        outbox.setApp(address(vault), true);
        vault.setRemoteApp(MINT);
        token.approve(address(vault), type(uint256).max);
    }

    function claim() external {
        token.claim();
    }

    function lock(uint256 amount, uint256 feeBps, bool longRecipient) external {
        uint256 bal = token.balanceOf(address(this));
        if (bal == 0) return;
        amount = 1 + amount % bal;
        uint256 fee = amount * (feeBps % 101) / 10_000;
        vault.lock(amount, fee, longRecipient ? 32 : 20, bytes32(bytes20(OTHER)));
        locked += amount;
    }

    function release(uint256 amount, uint256 feeBps) external {
        uint256 bal = token.balanceOf(address(vault));
        if (bal == 0) return;
        amount = 1 + amount % bal;
        uint256 fee = amount * (feeBps % 101) / 10_000;
        bytes memory payload =
            TusdcPayload.encode(TusdcPayload.Transfer(20, bytes32(bytes20(OTHER)), amount, fee));
        vault.onMessage(REMOTE, MINT, payload, address(this));
        released += amount;
    }

    function setRateLimit(uint128 capacity) external {
        vault.setRateLimit(capacity % (10 * CAP));
    }

    function pause(bool on) external {
        if (on) vault.pause();
        else vault.unpause();
    }

    /// Tokens leave the vault only through releases.
    function echidna_vaultConservesTokens() external view returns (bool) {
        return token.balanceOf(address(vault)) == locked - released;
    }

    /// The bucket never offers more than its capacity.
    function echidna_bucketWithinCapacity() external view returns (bool) {
        return vault.rateLimitAvailable() <= vault.rateLimitCapacity();
    }

    /// Supply is only created by the faucet: vault + harness + recipient = supply.
    function echidna_supplyAccounted() external view returns (bool) {
        return token.balanceOf(address(vault)) + token.balanceOf(address(this))
                + token.balanceOf(OTHER) == token.totalSupply();
    }
}

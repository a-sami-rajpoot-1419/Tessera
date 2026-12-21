// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { IERC20 } from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import { TUSDC } from "../../src/TUSDC.sol";
import { TesseraOutbox } from "../../src/TesseraOutbox.sol";
import { BridgeVault } from "../../src/BridgeVault.sol";
import { TusdcPayload } from "../../src/libraries/TusdcPayload.sol";

/// @dev Drives the vault with random locks, releases (as the inbox), rate-limit
/// changes and time jumps, and keeps ghost totals for the invariants.
contract VaultHandler is Test {
    bytes32 internal constant REMOTE = keccak256("cosmos:tessera-local-1");
    bytes32 internal constant MINT = bytes32(uint256(0xb17d6e));

    TUSDC public token;
    BridgeVault public vault;
    address public inbox;
    address[] public users;

    uint256 public locked;
    uint256 public released;
    uint256 public maxReleasedInWindow;
    uint256 internal windowStart;
    uint256 internal windowReleased;

    constructor(TUSDC token_, BridgeVault vault_, address inbox_) {
        token = token_;
        vault = vault_;
        inbox = inbox_;
        for (uint256 i = 0; i < 4; i++) {
            users.push(makeAddr(string.concat("user", vm.toString(i))));
        }
    }

    function lock(uint256 who, uint256 amount, uint256 feeBps) external {
        address u = users[who % users.length];
        // Fund directly: the faucet's daily cap would keep the vault too small
        // to ever reach the rate limit.
        if (token.balanceOf(u) == 0) deal(address(token), u, 10_000e18, true);
        amount = bound(amount, 1, token.balanceOf(u));
        uint256 fee = amount * bound(feeBps, 0, 100) / 10_000;
        vm.startPrank(u);
        token.approve(address(vault), amount);
        vault.lock(amount, fee, 20, bytes32(bytes20(u)));
        vm.stopPrank();
        locked += amount;
    }

    function release(uint256 to, uint256 amount, uint256 feeBps) external {
        uint256 avail = token.balanceOf(address(vault));
        if (avail == 0) return;
        amount = bound(amount, 1, avail);
        uint256 fee = amount * bound(feeBps, 0, 100) / 10_000;
        bytes memory payload = TusdcPayload.encode(
            TusdcPayload.Transfer({
                recipientLength: 20,
                recipient: bytes32(bytes20(users[to % users.length])),
                amount: amount,
                fee: fee
            })
        );
        vm.prank(inbox);
        try vault.onMessage(REMOTE, MINT, payload, address(this)) {
            released += amount;
            if (block.timestamp >= windowStart + 1 hours) {
                windowStart = block.timestamp;
                windowReleased = 0;
            }
            windowReleased += amount;
            if (windowReleased > maxReleasedInWindow) maxReleasedInWindow = windowReleased;
        } catch {
            // Rate limited: allowed, nothing moves.
        }
    }

    function warp(uint256 secs) external {
        vm.warp(block.timestamp + bound(secs, 1, 2 days));
    }
}

contract BridgeVaultInvariantTest is Test {
    uint128 internal constant CAP = 5000e18;
    TUSDC internal token;
    BridgeVault internal vault;
    VaultHandler internal handler;

    function setUp() public {
        vm.warp(1_700_000_000);
        token = new TUSDC();
        TesseraOutbox outbox = new TesseraOutbox(keccak256("eip155:31337"), address(this));
        address inbox = makeAddr("inbox");
        vault = new BridgeVault(
            IERC20(address(token)),
            outbox,
            inbox,
            keccak256("cosmos:tessera-local-1"),
            address(this),
            address(this),
            CAP
        );
        outbox.setApp(address(vault), true);
        vault.setRemoteApp(bytes32(uint256(0xb17d6e)));
        handler = new VaultHandler(token, vault, inbox);
        targetContract(address(handler));
    }

    /// Locked tokens are only ever moved out by proven releases (I-1 on Sepolia).
    function invariant_vaultConservesTokens() public view {
        assertEq(token.balanceOf(address(vault)), handler.locked() - handler.released());
    }

    /// Token-bucket bound: within any one-hour window at most the bucket's
    /// content at the start (<= CAP) plus one hour of refill (CAP) is released.
    function invariant_rateLimitBoundsReleases() public view {
        assertLe(handler.maxReleasedInWindow(), 2 * uint256(CAP));
        assertLe(vault.rateLimitAvailable(), CAP);
    }
}

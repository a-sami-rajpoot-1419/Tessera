// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { Ownable } from "@openzeppelin/contracts/access/Ownable.sol";
import { Pausable } from "@openzeppelin/contracts/utils/Pausable.sol";
import { IERC20 } from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import { TUSDC } from "../../src/TUSDC.sol";
import { TesseraOutbox } from "../../src/TesseraOutbox.sol";
import { BridgeVault } from "../../src/BridgeVault.sol";
import { RateLimit } from "../../src/libraries/RateLimit.sol";
import { TusdcPayload } from "../../src/libraries/TusdcPayload.sol";

contract BridgeVaultTest is Test {
    bytes32 internal constant LOCAL = keccak256("eip155:11155111");
    bytes32 internal constant REMOTE = keccak256("cosmos:pion-1");
    bytes32 internal constant MINT = bytes32(uint256(0xb17d6e));
    uint128 internal constant CAP = 100_000e18;

    TUSDC internal token;
    TesseraOutbox internal outbox;
    BridgeVault internal vault;
    address internal inbox = makeAddr("inbox");
    address internal guardian = makeAddr("guardian");
    address internal user = makeAddr("user");
    address internal executor = makeAddr("executor");
    address internal recipient = makeAddr("recipient");
    bytes32 internal neutronUser = bytes32(bytes20(keccak256("neutron-user")));

    function setUp() public {
        vm.warp(1_700_000_000);
        token = new TUSDC();
        outbox = new TesseraOutbox(LOCAL, address(this));
        vault = new BridgeVault(
            IERC20(address(token)), outbox, inbox, REMOTE, address(this), guardian, CAP
        );
        outbox.setApp(address(vault), true);
        vault.setRemoteApp(MINT);
        vm.startPrank(user);
        token.claim();
        token.approve(address(vault), type(uint256).max);
        vm.stopPrank();
    }

    function _payload(address to, uint256 amount, uint256 fee)
        internal
        pure
        returns (bytes memory)
    {
        return abi.encode(uint8(20), bytes32(bytes20(to)), amount, fee);
    }

    // ── lock
    // ────────────────────────────────────────────────────────────────

    function test_lockMovesTokensAndCommits() public {
        vm.prank(user);
        bytes32 id = vault.lock(100e18, 1e18, 20, neutronUser);
        assertEq(token.balanceOf(address(vault)), 100e18);
        assertEq(outbox.commitments(id), 1);
    }

    function test_lockBounds() public {
        vm.startPrank(user);
        vm.expectRevert(TusdcPayload.BadAmount.selector);
        vault.lock(0, 0, 20, neutronUser);
        vm.expectRevert(TusdcPayload.FeeTooHigh.selector);
        vault.lock(100e18, 1e18 + 1, 20, neutronUser);
        vm.expectRevert(TusdcPayload.BadRecipient.selector);
        vault.lock(100e18, 0, 21, neutronUser);
        vm.expectRevert(TusdcPayload.BadRecipient.selector);
        vault.lock(100e18, 0, 20, neutronUser | bytes32(uint256(1))); // bytes past 20 must be 0
        vm.expectRevert(TusdcPayload.BadRecipient.selector);
        vault.lock(100e18, 0, 32, bytes32(0));
        vm.expectRevert(TusdcPayload.BadAmount.selector);
        vault.lock(uint256(type(uint128).max) + 1, 0, 20, neutronUser);
        vm.stopPrank();
    }

    function test_lockAccepts32ByteRecipient() public {
        vm.prank(user);
        vault.lock(1e18, 0, 32, keccak256("contract"));
    }

    function test_lockNeedsRemoteApp() public {
        BridgeVault v = new BridgeVault(
            IERC20(address(token)), outbox, inbox, REMOTE, address(this), guardian, CAP
        );
        vm.expectRevert(BridgeVault.RemoteAppNotSet.selector);
        v.lock(1e18, 0, 20, neutronUser);
    }

    // ── onMessage
    // ───────────────────────────────────────────────────────────

    function _funded() internal {
        vm.prank(user);
        vault.lock(500e18, 0, 20, neutronUser);
    }

    function test_releasePaysRecipientAndExecutor() public {
        _funded();
        vm.prank(inbox);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 100e18, 1e18), executor);
        assertEq(token.balanceOf(recipient), 99e18);
        assertEq(token.balanceOf(executor), 1e18);
        assertEq(token.balanceOf(address(vault)), 400e18);
    }

    function test_releaseZeroFee() public {
        _funded();
        vm.prank(inbox);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 100e18, 0), executor);
        assertEq(token.balanceOf(executor), 0);
    }

    function test_onlyInbox() public {
        vm.expectRevert(BridgeVault.NotInbox.selector);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 1, 0), executor);
    }

    function test_sourceBinding() public {
        _funded();
        vm.startPrank(inbox);
        vm.expectRevert(BridgeVault.UnknownSource.selector);
        vault.onMessage(LOCAL, MINT, _payload(recipient, 1e18, 0), executor);
        vm.expectRevert(BridgeVault.UnknownSource.selector);
        vault.onMessage(REMOTE, bytes32(uint256(1)), _payload(recipient, 1e18, 0), executor);
        vm.stopPrank();
    }

    function test_releaseRejectsBadPayloads() public {
        _funded();
        vm.startPrank(inbox);
        vm.expectRevert(TusdcPayload.BadPayload.selector);
        vault.onMessage(REMOTE, MINT, hex"00", executor);
        vm.expectRevert(TusdcPayload.FeeTooHigh.selector);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 100e18, 2e18), executor);
        vm.expectRevert(TusdcPayload.BadRecipient.selector);
        vault.onMessage(
            REMOTE, MINT, abi.encode(uint8(32), keccak256("x"), uint256(1e18), uint256(0)), executor
        );
        vm.expectRevert(); // recipientLength word wider than uint8
        vault.onMessage(
            REMOTE, MINT, abi.encode(uint256(256), bytes32(0), uint256(1e18), uint256(0)), executor
        );
        vm.stopPrank();
    }

    // ── rate limit
    // ──────────────────────────────────────────────────────────

    function test_rateLimitBlocksThenRefills() public {
        vault.setRateLimit(100e18);
        _funded();
        vm.startPrank(inbox);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 100e18, 0), executor);
        vm.expectRevert(abi.encodeWithSelector(RateLimit.RateLimited.selector, 0));
        vault.onMessage(REMOTE, MINT, _payload(recipient, 1e18, 0), executor);
        vm.warp(block.timestamp + 30 minutes);
        assertEq(vault.rateLimitAvailable(), 50e18);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 50e18, 0), executor);
        vm.warp(block.timestamp + 10 hours);
        assertEq(vault.rateLimitAvailable(), 100e18); // capped at capacity
        vm.stopPrank();
    }

    function test_setRateLimitLowersAvailable() public {
        vault.setRateLimit(10e18);
        assertEq(vault.rateLimitAvailable(), 10e18);
        assertEq(vault.rateLimitCapacity(), 10e18);
    }

    // ── administration
    // ──────────────────────────────────────────────────────

    function test_pauseByGuardianUnpauseByOwnerOnly() public {
        vm.prank(guardian);
        vault.pause();
        vm.prank(user);
        vm.expectRevert(Pausable.EnforcedPause.selector);
        vault.lock(1e18, 0, 20, neutronUser);
        vm.prank(inbox);
        vm.expectRevert(Pausable.EnforcedPause.selector);
        vault.onMessage(REMOTE, MINT, _payload(recipient, 1, 0), executor);
        vm.prank(guardian);
        vm.expectRevert(
            abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, guardian)
        );
        vault.unpause();
        vault.unpause();
        vm.prank(user);
        vault.lock(1e18, 0, 20, neutronUser);
    }

    function test_pauseAccess() public {
        vm.prank(user);
        vm.expectRevert(BridgeVault.NotGuardianOrOwner.selector);
        vault.pause();
        vault.pause(); // owner may pause
    }

    function test_remoteAppSetOnce() public {
        vm.expectRevert(BridgeVault.RemoteAppAlreadySet.selector);
        vault.setRemoteApp(bytes32(uint256(1)));
        BridgeVault v = new BridgeVault(
            IERC20(address(token)), outbox, inbox, REMOTE, address(this), guardian, CAP
        );
        vm.expectRevert(BridgeVault.ZeroValue.selector);
        v.setRemoteApp(bytes32(0));
    }

    function test_guardianRotation() public {
        vault.setGuardian(user);
        assertEq(vault.guardian(), user);
        vm.expectRevert(BridgeVault.ZeroValue.selector);
        vault.setGuardian(address(0));
    }

    function test_constructorRejectsZero() public {
        vm.expectRevert(BridgeVault.ZeroValue.selector);
        new BridgeVault(IERC20(address(0)), outbox, inbox, REMOTE, address(this), guardian, CAP);
    }

    function test_twoStepOwnership() public {
        vault.transferOwnership(user);
        assertEq(vault.owner(), address(this));
        vm.prank(user);
        vault.acceptOwnership();
        assertEq(vault.owner(), user);
    }

    // ── fuzz
    // ────────────────────────────────────────────────────────────────

    function testFuzz_releaseSplitsExactly(uint256 amount, uint256 fee) public {
        amount = bound(amount, 1, 500e18);
        fee = bound(fee, 0, amount / 100);
        _funded();
        vm.prank(inbox);
        vault.onMessage(REMOTE, MINT, _payload(recipient, amount, fee), executor);
        assertEq(token.balanceOf(recipient) + token.balanceOf(executor), amount);
        assertEq(token.balanceOf(executor), fee);
    }
}

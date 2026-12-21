// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { Ownable } from "@openzeppelin/contracts/access/Ownable.sol";
import { TesseraOutbox } from "../../src/TesseraOutbox.sol";
import { Message, MessageLib } from "../../src/libraries/Message.sol";

contract TesseraOutboxTest is Test {
    bytes32 internal constant LOCAL = keccak256("eip155:11155111");
    bytes32 internal constant REMOTE = keccak256("cosmos:pion-1");
    bytes32 internal constant BASE =
        0x4b64ee5fb91616de713c69291232571dc49e68e781e8e6926d50f69c030d5300;

    TesseraOutbox internal outbox;
    address internal app = makeAddr("app");

    event MessageSent(bytes32 indexed id, Message message);

    function setUp() public {
        outbox = new TesseraOutbox(LOCAL, address(this));
        outbox.setApp(app, true);
    }

    function test_sendWritesCommitmentAtErc7201Slot() public {
        vm.prank(app);
        bytes32 id = outbox.send(REMOTE, bytes32(uint256(7)), hex"abcd");
        assertEq(outbox.commitments(id), 1);
        // The storage proof on Neutron reads exactly this slot.
        assertEq(uint256(vm.load(address(outbox), keccak256(abi.encode(id, BASE)))), 1);
        assertEq(outbox.nonce(), 1);
        // The nonce lives at base + 1 in the namespace.
        assertEq(uint256(vm.load(address(outbox), bytes32(uint256(BASE) + 1))), 1);
    }

    function test_idMatchesEmittedMessage() public {
        Message memory m = Message(
            1, LOCAL, MessageLib.toBytes32(app), 0, REMOTE, bytes32(uint256(7)), hex"abcd"
        );
        vm.expectEmit(address(outbox));
        emit MessageSent(MessageLib.id(m), m);
        vm.prank(app);
        outbox.send(REMOTE, bytes32(uint256(7)), hex"abcd");
    }

    function test_noncesIncrementAndIdsDiffer() public {
        vm.startPrank(app);
        bytes32 a = outbox.send(REMOTE, bytes32(0), "");
        bytes32 b = outbox.send(REMOTE, bytes32(0), "");
        vm.stopPrank();
        assertTrue(a != b);
        assertEq(outbox.nonce(), 2);
    }

    function test_onlyRegisteredApps() public {
        vm.expectRevert(TesseraOutbox.NotApp.selector);
        outbox.send(REMOTE, bytes32(0), "");
        outbox.setApp(app, false);
        vm.prank(app);
        vm.expectRevert(TesseraOutbox.NotApp.selector);
        outbox.send(REMOTE, bytes32(0), "");
    }

    function test_payloadLimit() public {
        vm.startPrank(app);
        outbox.send(REMOTE, bytes32(0), new bytes(1024));
        vm.expectRevert(TesseraOutbox.PayloadTooLarge.selector);
        outbox.send(REMOTE, bytes32(0), new bytes(1025));
        vm.stopPrank();
    }

    function test_setAppOnlyOwnerAndNonZero() public {
        vm.prank(app);
        vm.expectRevert(abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, app));
        outbox.setApp(app, true);
        vm.expectRevert(TesseraOutbox.ZeroAddress.selector);
        outbox.setApp(address(0), true);
    }

    function testFuzz_commitmentAlwaysAtSlot(bytes32 dstApp, bytes calldata payload) public {
        vm.assume(payload.length <= 1024);
        vm.prank(app);
        bytes32 id = outbox.send(REMOTE, dstApp, payload);
        assertEq(uint256(vm.load(address(outbox), keccak256(abi.encode(id, BASE)))), 1);
    }
}

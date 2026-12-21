// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { TesseraInbox } from "../../src/TesseraInbox.sol";
import { Ics23 } from "../../src/libraries/Ics23.sol";
import { Message } from "../../src/libraries/Message.sol";
import { Fixtures } from "../helpers/Fixtures.sol";
import { NeutronToSepoliaTest } from "../e2e/NeutronToSepolia.t.sol";

/// @dev Replays the real devnet message from random executors, mutating
/// fields at random, as often as the fuzzer likes.
contract InboxHandler is Test {
    TesseraInbox internal inbox;
    Message internal m;
    uint64 internal height;
    Ics23.WasmProof internal proofStore;
    uint256 public successes;

    constructor(TesseraInbox inbox_, Message memory m_, uint64 height_) {
        inbox = inbox_;
        m = m_;
        height = height_;
    }

    function execute(address executor, uint8 mutation, uint256 salt) external {
        Message memory t = m;
        if (mutation % 4 == 1) t.nonce = uint64(salt);
        if (mutation % 4 == 2) t.srcApp = bytes32(salt);
        if (mutation % 4 == 3 && t.payload.length > 0) {
            t.payload[salt % t.payload.length] ^= bytes1(uint8(1 + salt % 255));
        }
        Ics23.WasmProof memory p = Fixtures.wasmProof("test/fixtures/e2e/neutron-burn.json").proof;
        vm.prank(executor);
        try inbox.execute(t, height, p) {
            successes++;
        } catch { }
    }
}

contract InboxInvariantTest is NeutronToSepoliaTest {
    InboxHandler internal handler;

    function setUp() public override {
        super.setUp();
        handler = new InboxHandler(inbox, m, height);
        targetContract(address(handler));
    }

    /// A proven message executes at most once, and only the proven bytes do.
    function invariant_atMostOneExecution() public view {
        assertLe(handler.successes(), 1);
        uint256 r = token.balanceOf(recipient);
        assertTrue(r == 0 || r == 198e18);
        assertGe(token.balanceOf(address(vault)), 800e18);
    }
}

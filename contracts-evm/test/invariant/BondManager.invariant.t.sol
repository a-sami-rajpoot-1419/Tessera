// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { BondFuzz } from "../fuzz/BondFuzz.sol";

/// @dev Forwards to the harness and lets forge advance time, which echidna and medusa do on
/// their own, so withdrawals past the delay are reached.
contract BondHandler is Test {
    BondFuzz public immutable h;

    constructor(BondFuzz h_) {
        h = h_;
    }

    function deposit(uint8 who, uint96 amount) external {
        h.deposit(who, amount);
    }

    function request(uint8 who, uint96 amount) external {
        h.request(who, amount);
    }

    function cancel(uint8 who) external {
        h.cancel(who);
    }

    /// @dev Requests and waits out the delay when needed, so withdrawals are reached.
    function withdraw(uint8 who, uint96 amount) external {
        h.request(who, amount);
        vm.warp(block.timestamp + 1 hours);
        h.withdraw(who);
    }

    function lock(uint8 who) external {
        h.lock(who);
    }

    function unlock(uint8 who) external {
        h.unlock(who);
    }

    function slash(uint8 who, uint8 challenger) external {
        h.slash(who, challenger);
    }

    function warp(uint32 secs) external {
        vm.warp(block.timestamp + (secs % 2 hours));
    }
}

/// @notice Runs the echidna/medusa bond harness under forge's invariant fuzzer too, so its
/// properties are checked in CI on every change.
/// forge-config: default.invariant.depth = 40
contract BondManagerInvariantTest is Test {
    BondFuzz internal h;

    function setUp() public {
        h = new BondFuzz{ value: 100 ether }();
        targetContract(address(new BondHandler(h)));
    }

    function invariant_contractHoldsAccountedBalance() public view {
        assertTrue(h.echidna_contractHoldsAccountedBalance());
    }

    function invariant_ethConserved() public view {
        assertTrue(h.echidna_ethConserved());
    }

    function invariant_sumOfAccounts() public view {
        assertTrue(h.echidna_sumOfAccounts());
    }

    /// @dev The slash and withdraw actions enable themselves (deposit, lock, request, wait), so
    /// any call to them reaches the transition; this checks that directly.
    function test_handlerReachesSlashAndWithdrawal() public {
        BondHandler handler = new BondHandler(h);
        handler.slash(0, 1);
        handler.withdraw(2, 5);
        assertEq(h.slashes(), 1);
        assertEq(h.withdrawals(), 1);
        assertTrue(h.echidna_ethConserved());
        assertTrue(h.echidna_contractHoldsAccountedBalance());
    }

    function invariant_accountsConsistent() public view {
        assertTrue(h.echidna_accountsConsistent());
    }
}

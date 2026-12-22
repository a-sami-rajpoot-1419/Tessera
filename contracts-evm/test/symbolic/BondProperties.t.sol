// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { BondManager } from "../../src/BondManager.sol";

/// @notice halmos: slash accounting holds for every bond size and deposit (ADR 0006).
contract BondSymbolicProperties is Test {
    function check_slashSplitsExactly(uint256 minBond, uint256 amount) public {
        vm.assume(minBond >= 2 && minBond <= amount && amount <= 1e30);
        BondManager b = new BondManager(minBond, 1 hours);
        address r = address(0xbeef);
        address c = address(0xcafe);
        vm.deal(r, amount);
        vm.prank(r);
        b.deposit{ value: amount }();
        b.lock(r);
        b.slash(r, c);
        uint256 reward = b.accountOf(c).balance;
        uint256 burned = b.totalBurned();
        assert(reward + burned == minBond);
        assert(reward <= burned && burned - reward <= 1);
        assert(b.accountOf(r).balance == amount - minBond);
        assert(b.totalBalance() == amount - burned);
        assert(address(b).balance == b.totalBalance());
    }

    function check_lockNeverExceedsAvailable(uint256 minBond, uint256 amount, uint256 req) public {
        vm.assume(minBond >= 2 && amount <= 1e30 && amount > 0);
        BondManager b = new BondManager(minBond, 1 hours);
        address r = address(0xbeef);
        vm.deal(r, amount);
        vm.startPrank(r);
        b.deposit{ value: amount }();
        if (req > 0 && req <= amount) b.requestWithdrawal(req);
        vm.stopPrank();
        try b.lock(r) {
            BondManager.Account memory a = b.accountOf(r);
            assert(a.locked + a.withdrawing <= a.balance);
        } catch {
            assert(b.available(r) < minBond);
        }
    }
}

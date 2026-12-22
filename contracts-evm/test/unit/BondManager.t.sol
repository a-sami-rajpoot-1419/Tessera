// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { BondManager } from "../../src/BondManager.sol";

/// @dev Reverts on any ETH it receives, to check a withdrawal failure is not swallowed.
contract RejectsEth {
    function deposit(BondManager b) external payable {
        b.deposit{ value: msg.value }();
    }

    function request(BondManager b, uint256 a) external {
        b.requestWithdrawal(a);
    }

    function withdraw(BondManager b) external {
        b.withdraw();
    }
}

contract BondManagerTest is Test {
    uint256 internal constant MIN = 0.01 ether;
    uint64 internal constant DELAY = 1 hours;
    address internal constant BURN = 0x000000000000000000000000000000000000dEaD;

    BondManager internal b;
    address internal r = makeAddr("relayer");
    address internal c = makeAddr("challenger");

    function setUp() public {
        b = new BondManager(MIN, DELAY); // this test plays the light client
        vm.deal(r, 1 ether);
        vm.prank(r);
        b.deposit{ value: 1 ether }();
    }

    function test_constructor() public {
        assertEq(b.lightClient(), address(this));
        vm.expectRevert(BondManager.InvalidParameter.selector);
        new BondManager(1, DELAY);
        vm.expectRevert(BondManager.InvalidParameter.selector);
        new BondManager(MIN, 0);
    }

    function test_depositZeroReverts() public {
        vm.expectRevert(BondManager.ZeroAmount.selector);
        b.deposit();
    }

    function test_withdrawAfterDelay() public {
        vm.startPrank(r);
        vm.expectRevert(BondManager.ZeroAmount.selector);
        b.requestWithdrawal(0);
        vm.expectRevert(
            abi.encodeWithSelector(BondManager.InsufficientAvailable.selector, 1 ether, 2 ether)
        );
        b.requestWithdrawal(2 ether);
        b.requestWithdrawal(0.4 ether);
        assertEq(b.available(r), 0.6 ether);
        uint64 at = b.accountOf(r).withdrawableAt;
        vm.expectRevert(abi.encodeWithSelector(BondManager.WithdrawalNotReady.selector, at));
        b.withdraw();
        vm.warp(at);
        b.withdraw();
        vm.stopPrank();
        assertEq(r.balance, 0.4 ether);
        assertEq(b.totalBalance(), 0.6 ether);
        assertEq(address(b).balance, 0.6 ether);
        vm.prank(r);
        vm.expectRevert(BondManager.NothingToWithdraw.selector);
        b.withdraw();
    }

    function test_cancelWithdrawal() public {
        vm.startPrank(r);
        vm.expectRevert(BondManager.NothingToWithdraw.selector);
        b.cancelWithdrawal();
        b.requestWithdrawal(1 ether);
        assertEq(b.available(r), 0);
        b.cancelWithdrawal();
        vm.stopPrank();
        assertEq(b.available(r), 1 ether);
    }

    /// @dev E9: bond locked by a pending header cannot be withdrawn.
    function test_lockedBondCannotBeWithdrawn() public {
        b.lock(r);
        vm.prank(r);
        vm.expectRevert(
            abi.encodeWithSelector(
                BondManager.InsufficientAvailable.selector, 1 ether - MIN, 1 ether
            )
        );
        b.requestWithdrawal(1 ether);
        b.unlock(r);
        vm.prank(r);
        b.requestWithdrawal(1 ether);
    }

    function test_withdrawingBondCannotBeLocked() public {
        vm.prank(r);
        b.requestWithdrawal(1 ether - MIN + 1);
        vm.expectRevert(
            abi.encodeWithSelector(BondManager.InsufficientAvailable.selector, MIN - 1, MIN)
        );
        b.lock(r);
    }

    function test_onlyLightClient() public {
        vm.startPrank(r);
        vm.expectRevert(BondManager.OnlyLightClient.selector);
        b.lock(r);
        vm.expectRevert(BondManager.OnlyLightClient.selector);
        b.unlock(r);
        vm.expectRevert(BondManager.OnlyLightClient.selector);
        b.slash(r, c);
        vm.stopPrank();
    }

    function test_slashSplitsHalfToChallengerHalfBurned() public {
        b.lock(r);
        uint256 burnBefore = BURN.balance;
        vm.expectEmit(address(b));
        emit BondManager.Slashed(r, c, MIN / 2, MIN - MIN / 2);
        b.slash(r, c);
        assertEq(b.accountOf(r).balance, 1 ether - MIN);
        assertEq(b.accountOf(r).locked, 0);
        assertEq(b.accountOf(c).balance, MIN / 2);
        assertEq(BURN.balance - burnBefore, MIN - MIN / 2);
        assertEq(b.totalBalance(), 1 ether - (MIN - MIN / 2));
        assertEq(address(b).balance, b.totalBalance());
        // The reward is an ordinary bond the challenger can withdraw.
        vm.prank(c);
        b.requestWithdrawal(MIN / 2);
    }

    function test_slashWithoutLockReverts() public {
        vm.expectRevert();
        b.slash(r, c);
    }

    function test_failedTransferReverts() public {
        RejectsEth x = new RejectsEth();
        x.deposit{ value: 1 ether }(b);
        x.request(b, 1 ether);
        vm.warp(block.timestamp + DELAY);
        vm.expectRevert();
        x.withdraw(b);
        assertEq(b.accountOf(address(x)).withdrawing, 1 ether);
    }
}

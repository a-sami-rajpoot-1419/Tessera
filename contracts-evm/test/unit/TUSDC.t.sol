// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { TUSDC } from "../../src/TUSDC.sol";

contract TUSDCTest is Test {
    TUSDC internal t;

    function setUp() public {
        t = new TUSDC();
        vm.warp(1_700_000_000);
    }

    function test_metadata() public view {
        assertEq(t.name(), "Test USDC");
        assertEq(t.symbol(), "tUSDC");
        assertEq(t.decimals(), 18);
    }

    function test_claimAndCooldown() public {
        t.claim();
        assertEq(t.balanceOf(address(this)), t.CLAIM_AMOUNT());
        uint256 next = block.timestamp + t.CLAIM_COOLDOWN();
        vm.expectRevert(abi.encodeWithSelector(TUSDC.ClaimTooSoon.selector, next));
        t.claim();
        vm.warp(next);
        t.claim();
        assertEq(t.balanceOf(address(this)), 2 * t.CLAIM_AMOUNT());
    }
}

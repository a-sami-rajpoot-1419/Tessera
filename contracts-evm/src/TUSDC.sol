// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { ERC20 } from "@openzeppelin/contracts/token/ERC20/ERC20.sol";

/// @title TUSDC
/// @notice Test token for the Tessera bridge. Canonical on Sepolia: the only way to create it is
/// the public faucet, and the bridge only locks and releases it (SPEC §8.1).
contract TUSDC is ERC20 {
    uint256 public constant CLAIM_AMOUNT = 1000 * 1e18;
    uint256 public constant CLAIM_COOLDOWN = 24 hours;

    mapping(address account => uint256) public lastClaim;

    event Claimed(address indexed to, uint256 amount);

    error ClaimTooSoon(uint256 nextClaimAt);

    constructor() ERC20("Test USDC", "tUSDC") { }

    /// @notice Claim CLAIM_AMOUNT, at most once per CLAIM_COOLDOWN per address.
    function claim() external {
        uint256 last = lastClaim[msg.sender];
        // A cooldown measured in hours; validator timestamp drift of seconds is harmless.
        // slither-disable-next-line timestamp
        if (last != 0 && block.timestamp < last + CLAIM_COOLDOWN) {
            revert ClaimTooSoon(last + CLAIM_COOLDOWN);
        }
        lastClaim[msg.sender] = block.timestamp;
        _mint(msg.sender, CLAIM_AMOUNT);
        emit Claimed(msg.sender, CLAIM_AMOUNT);
    }
}

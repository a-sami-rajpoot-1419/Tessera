// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Address } from "@openzeppelin/contracts/utils/Address.sol";
import { ReentrancyGuard } from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";

/// @title BondManager
/// @notice ETH bonds of header relayers (SPEC §6.2, §9). Each pending header locks `minBond`
/// of its submitter until it is finalized, or slashed by a successful challenge: half to the
/// challenger, half burned (ADR 0006). Deployed by, and only driven by, the light client.
contract BondManager is ReentrancyGuard {
    /// @notice Where the burned half of a slash goes.
    address public constant BURN_ADDRESS = 0x000000000000000000000000000000000000dEaD;

    struct Account {
        uint256 balance; // all ETH credited to the account, including locked and withdrawing
        uint256 locked; // held by pending headers
        uint256 withdrawing; // requested for withdrawal, no longer usable as bond
        uint64 withdrawableAt;
    }

    address public immutable lightClient;
    uint256 public immutable minBond;
    uint64 public immutable withdrawalDelay;

    /// @notice Sum of every account's balance; the contract holds at least this much ETH.
    uint256 public totalBalance;
    uint256 public totalBurned;

    mapping(address => Account) private _accounts;

    event Deposited(address indexed relayer, uint256 amount);
    event WithdrawalRequested(address indexed relayer, uint256 amount, uint64 withdrawableAt);
    event WithdrawalCancelled(address indexed relayer, uint256 amount);
    event Withdrawn(address indexed relayer, uint256 amount);
    event Locked(address indexed relayer, uint256 amount);
    event Unlocked(address indexed relayer, uint256 amount);
    event Slashed(
        address indexed relayer, address indexed challenger, uint256 reward, uint256 burned
    );

    error OnlyLightClient();
    error ZeroAmount();
    error InsufficientAvailable(uint256 available, uint256 needed);
    error NothingToWithdraw();
    error WithdrawalNotReady(uint64 withdrawableAt);
    error InvalidParameter();

    modifier onlyLightClient() {
        if (msg.sender != lightClient) revert OnlyLightClient();
        _;
    }

    constructor(uint256 minBond_, uint64 withdrawalDelay_) {
        if (minBond_ < 2 || withdrawalDelay_ == 0) revert InvalidParameter();
        lightClient = msg.sender;
        minBond = minBond_;
        withdrawalDelay = withdrawalDelay_;
    }

    function deposit() external payable {
        if (msg.value == 0) revert ZeroAmount();
        _accounts[msg.sender].balance += msg.value;
        totalBalance += msg.value;
        emit Deposited(msg.sender, msg.value);
    }

    /// @notice Moves `amount` of unlocked bond into withdrawal. It can be withdrawn after
    /// `withdrawalDelay`; a new request restarts the delay for everything withdrawing.
    function requestWithdrawal(uint256 amount) external {
        if (amount == 0) revert ZeroAmount();
        Account storage a = _accounts[msg.sender];
        uint256 free = _available(a);
        if (amount > free) revert InsufficientAvailable(free, amount);
        a.withdrawing += amount;
        a.withdrawableAt = uint64(block.timestamp) + withdrawalDelay;
        emit WithdrawalRequested(msg.sender, amount, a.withdrawableAt);
    }

    function cancelWithdrawal() external {
        Account storage a = _accounts[msg.sender];
        uint256 amount = a.withdrawing;
        if (amount == 0) revert NothingToWithdraw();
        a.withdrawing = 0;
        emit WithdrawalCancelled(msg.sender, amount);
    }

    function withdraw() external nonReentrant {
        Account storage a = _accounts[msg.sender];
        uint256 amount = a.withdrawing;
        if (amount == 0) revert NothingToWithdraw();
        // slither-disable-next-line timestamp
        if (block.timestamp < a.withdrawableAt) revert WithdrawalNotReady(a.withdrawableAt);
        a.withdrawing = 0;
        a.balance -= amount;
        totalBalance -= amount;
        emit Withdrawn(msg.sender, amount);
        Address.sendValue(payable(msg.sender), amount);
    }

    /// @notice Locks `minBond` of `relayer` for a pending header.
    function lock(address relayer) external onlyLightClient {
        Account storage a = _accounts[relayer];
        uint256 free = _available(a);
        if (free < minBond) revert InsufficientAvailable(free, minBond);
        a.locked += minBond;
        emit Locked(relayer, minBond);
    }

    function unlock(address relayer) external onlyLightClient {
        _accounts[relayer].locked -= minBond;
        emit Unlocked(relayer, minBond);
    }

    /// @notice Slashes one locked `minBond`: half is credited to the challenger's account (it can
    /// withdraw it like any bond), the rest is sent to the burn address. Crediting instead of
    /// sending means a challenger contract cannot re-enter or block the slash.
    function slash(address relayer, address challenger) external nonReentrant onlyLightClient {
        Account storage a = _accounts[relayer];
        a.locked -= minBond;
        a.balance -= minBond;
        uint256 reward = minBond / 2;
        uint256 burned = minBond - reward;
        _accounts[challenger].balance += reward;
        totalBalance -= burned;
        totalBurned += burned;
        emit Slashed(relayer, challenger, reward, burned);
        Address.sendValue(payable(BURN_ADDRESS), burned);
    }

    function accountOf(address relayer) external view returns (Account memory) {
        return _accounts[relayer];
    }

    /// @notice Bond that can back a new header or be requested for withdrawal.
    function available(address relayer) external view returns (uint256) {
        return _available(_accounts[relayer]);
    }

    function _available(Account storage a) private view returns (uint256) {
        return a.balance - a.locked - a.withdrawing;
    }
}

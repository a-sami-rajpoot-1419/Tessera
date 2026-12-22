// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { BondManager } from "../../src/BondManager.sol";

/// @dev A relayer account the harness drives; it holds its own bond.
contract BondActor {
    BondManager internal immutable b;

    constructor(BondManager b_) {
        b = b_;
    }

    receive() external payable { }

    function deposit(uint256 amount) external {
        b.deposit{ value: amount }();
    }

    function request(uint256 amount) external {
        b.requestWithdrawal(amount);
    }

    function cancel() external {
        b.cancelWithdrawal();
    }

    function withdraw() external {
        b.withdraw();
    }
}

/// @notice Stateful fuzzing harness for echidna and medusa (no cheatcodes). The harness is the
/// light client of its BondManager; three actors deposit, withdraw, get locked and slashed.
/// Properties: ETH is conserved, the contract holds exactly the accounted balance, and no
/// account has more locked or withdrawing than its balance.
contract BondFuzz {
    uint256 internal constant MIN = 1e15;

    BondManager internal b;
    BondActor[3] internal actors;
    uint256 internal deposited;
    uint256 internal withdrawn;
    uint256 public withdrawals;
    uint256 public slashes;

    constructor() payable {
        b = new BondManager(MIN, 1 hours);
        for (uint256 i = 0; i < 3; ++i) {
            actors[i] = new BondActor(b);
        }
    }

    function deposit(uint8 who, uint96 amount) external {
        _deposit(actors[who % 3], 1 + (uint256(amount) % 1 ether));
    }

    function _deposit(BondActor a, uint256 v) internal {
        if (address(this).balance < v) return;
        payable(address(a)).transfer(v);
        a.deposit(v);
        deposited += v;
    }

    // Actions skip states where they would revert, so call sequences stay meaningful; the
    // reverting paths are covered by the unit tests.

    function request(uint8 who, uint96 amount) external {
        BondActor a = actors[who % 3];
        if (b.available(address(a)) == 0) _deposit(a, MIN);
        uint256 free = b.available(address(a));
        if (free == 0) return;
        a.request(1 + (uint256(amount) % free));
    }

    function cancel(uint8 who) external {
        BondActor a = actors[who % 3];
        if (b.accountOf(address(a)).withdrawing == 0) return;
        a.cancel();
    }

    function withdraw(uint8 who) external {
        BondActor a = actors[who % 3];
        BondManager.Account memory acc = b.accountOf(address(a));
        if (acc.withdrawing == 0 || block.timestamp < acc.withdrawableAt) return;
        a.withdraw();
        withdrawn += acc.withdrawing;
        ++withdrawals;
    }

    function lock(uint8 who) external {
        address a = address(actors[who % 3]);
        if (b.available(a) < MIN) return;
        b.lock(a);
    }

    function unlock(uint8 who) external {
        address a = address(actors[who % 3]);
        if (b.accountOf(a).locked < MIN) return;
        b.unlock(a);
    }

    /// @dev Deposits and locks first when needed, so every call reaches a slash.
    function slash(uint8 who, uint8 challenger) external {
        address a = address(actors[who % 3]);
        if (b.accountOf(a).locked < MIN) {
            if (b.available(a) < MIN) _deposit(actors[who % 3], MIN);
            if (b.available(a) < MIN) return;
            b.lock(a);
        }
        b.slash(a, address(actors[challenger % 3]));
        ++slashes;
    }

    function echidna_contractHoldsAccountedBalance() external view returns (bool) {
        return address(b).balance == b.totalBalance();
    }

    function echidna_ethConserved() external view returns (bool) {
        return deposited == b.totalBalance() + withdrawn + b.totalBurned();
    }

    function echidna_sumOfAccounts() external view returns (bool) {
        uint256 sum;
        for (uint256 i = 0; i < 3; ++i) {
            sum += b.accountOf(address(actors[i])).balance;
        }
        return sum == b.totalBalance();
    }

    function echidna_accountsConsistent() external view returns (bool) {
        for (uint256 i = 0; i < 3; ++i) {
            BondManager.Account memory a = b.accountOf(address(actors[i]));
            if (a.locked + a.withdrawing > a.balance) return false;
        }
        return true;
    }
}

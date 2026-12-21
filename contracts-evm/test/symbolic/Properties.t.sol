// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { TusdcPayload } from "../../src/libraries/TusdcPayload.sol";
import { RateLimit } from "../../src/libraries/RateLimit.sol";

/// @dev Exposes the libraries for symbolic execution.
contract PayloadProbe {
    function checkBounds(TusdcPayload.Transfer memory t) external pure {
        TusdcPayload.checkBounds(t);
    }

    function encode(TusdcPayload.Transfer memory t) external pure returns (bytes memory) {
        return TusdcPayload.encode(t);
    }

    function decode(bytes calldata payload) external pure returns (TusdcPayload.Transfer memory) {
        return TusdcPayload.decode(payload);
    }
}

contract BucketProbe {
    using RateLimit for RateLimit.Bucket;

    RateLimit.Bucket internal b;

    function init(uint128 capacity, uint128 available, uint64 updatedAt) external {
        b = RateLimit.Bucket(capacity, available, updatedAt);
    }

    function current() external view returns (uint256) {
        return b.current();
    }

    function consume(uint256 amount) external {
        b.consume(amount);
    }

    function setCapacity(uint128 capacity) external {
        b.setCapacity(capacity);
    }

    function state() external view returns (uint128, uint128) {
        return (b.capacity, b.available);
    }
}

/// @notice Symbolic properties, proved for all inputs by halmos (`check_*`).
/// Forge does not run these; `make audit` runs halmos.
contract SymbolicProperties is Test {
    PayloadProbe internal p = new PayloadProbe();
    BucketProbe internal bucket = new BucketProbe();

    /// Every accepted transfer has 1 <= amount < 2^128 and fee <= 1% of amount.
    function check_acceptedTransferIsBounded(uint8 len, bytes32 r, uint256 amount, uint256 fee)
        public
        view
    {
        TusdcPayload.Transfer memory t = TusdcPayload.Transfer(len, r, amount, fee);
        try p.checkBounds(t) {
            assert(amount >= 1 && amount < 2 ** 128);
            assert(fee <= amount / 100);
            assert(len == 20 || len == 32);
            assert(r != bytes32(0));
        } catch { }
    }

    /// Encoding then decoding gives back the same transfer.
    function check_payloadRoundTrip(uint8 len, bytes32 r, uint256 amount, uint256 fee) public view {
        TusdcPayload.Transfer memory t = TusdcPayload.Transfer(len, r, amount, fee);
        TusdcPayload.Transfer memory u = p.decode(p.encode(t));
        assert(u.recipientLength == len && u.recipient == r && u.amount == amount && u.fee == fee);
    }

    /// The bucket never offers more than its capacity, and a successful consume
    /// takes exactly the amount from what was available.
    function check_bucketBounded(
        uint128 capacity,
        uint128 available,
        uint64 updatedAt,
        uint64 dt,
        uint256 amount
    ) public {
        vm.assume(available <= capacity);
        vm.warp(uint256(updatedAt) + dt);
        bucket.init(capacity, available, updatedAt);
        uint256 before = bucket.current();
        assert(before <= capacity);
        try bucket.consume(amount) {
            (, uint128 avail) = bucket.state();
            assert(amount <= before && avail == before - amount);
        } catch {
            assert(amount > before);
        }
    }

    /// Lowering the capacity never leaves more available than the new capacity.
    function check_setCapacityClamps(
        uint128 capacity,
        uint128 available,
        uint64 updatedAt,
        uint128 newCapacity
    ) public {
        vm.assume(available <= capacity);
        vm.warp(updatedAt);
        bucket.init(capacity, available, updatedAt);
        bucket.setCapacity(newCapacity);
        (uint128 c, uint128 a) = bucket.state();
        assert(c == newCapacity && a <= newCapacity);
    }
}

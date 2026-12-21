// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @title RateLimit
/// @notice Token bucket that refills linearly to `capacity` over one hour (SPEC §8.3).
library RateLimit {
    uint256 internal constant REFILL_PERIOD = 1 hours;

    struct Bucket {
        uint128 capacity;
        uint128 available;
        uint64 updatedAt;
    }

    error RateLimited(uint256 available);

    function setCapacity(Bucket storage b, uint128 capacity) internal {
        b.available = uint128(_min(current(b), capacity));
        b.capacity = capacity;
        b.updatedAt = uint64(block.timestamp);
    }

    /// @notice Amount that can be consumed now.
    function current(Bucket storage b) internal view returns (uint256) {
        uint256 refill = (uint256(b.capacity) * (block.timestamp - b.updatedAt)) / REFILL_PERIOD;
        return _min(uint256(b.available) + refill, b.capacity);
    }

    // The bucket is time-based by design; drift of a few seconds moves at most
    // capacity * drift / 1h of allowance.
    // slither-disable-next-line timestamp
    function consume(Bucket storage b, uint256 amount) internal {
        uint256 avail = current(b);
        if (amount > avail) revert RateLimited(avail);
        b.available = uint128(avail - amount);
        b.updatedAt = uint64(block.timestamp);
    }

    // slither-disable-next-line timestamp
    function _min(uint256 a, uint256 c) private pure returns (uint256) {
        return a < c ? a : c;
    }
}

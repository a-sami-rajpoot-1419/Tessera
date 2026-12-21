// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { ILightClient } from "../../src/interfaces/ILightClient.sol";

/// @dev Test double for the Tendermint light client: app hashes are set directly. Proof
/// verification in the Inbox stays real.
contract MockLightClient is ILightClient {
    mapping(uint64 height => bytes32) public appHashes;
    bool public frozen;

    error NotFinalized(uint64 height);
    error Frozen();

    function set(uint64 height, bytes32 appHash) external {
        appHashes[height] = appHash;
    }

    function setFrozen(bool f) external {
        frozen = f;
    }

    function finalizedAppHash(uint64 height) external view returns (bytes32 h) {
        if (frozen) revert Frozen();
        h = appHashes[height];
        if (h == bytes32(0)) revert NotFinalized(height);
    }
}

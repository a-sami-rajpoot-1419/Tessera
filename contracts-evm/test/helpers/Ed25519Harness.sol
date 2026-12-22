// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Ed25519 } from "../../src/libraries/Ed25519.sol";
import { Sha512 } from "../../src/libraries/Sha512.sol";

/// @dev Exposes the libraries so each case runs in its own call frame.
contract Ed25519Harness {
    function verify(bytes32 pk, bytes calldata sig, bytes calldata message)
        external
        view
        returns (bool)
    {
        return Ed25519.verify(pk, sig, message);
    }

    function sha512(bytes calldata data) external pure returns (bytes memory) {
        (bytes32 a, bytes32 b) = Sha512.hash(data);
        return abi.encodePacked(a, b);
    }

    function decompress(bytes32 encoded) external view returns (bool, uint256, uint256) {
        return Ed25519.decompress(encoded);
    }
}

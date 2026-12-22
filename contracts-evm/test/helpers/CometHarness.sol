// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { ITendermintLightClient as T } from "../../src/interfaces/ITendermintLightClient.sol";
import { CometEncoding } from "../../src/libraries/CometEncoding.sol";

/// @dev Exposes CometEncoding, whose functions take calldata.
contract CometHarness {
    function headerHash(T.Header calldata h) external pure returns (bytes32) {
        return CometEncoding.headerHash(h);
    }

    function validatorSetHash(T.Validator[] calldata v) external pure returns (bytes32) {
        return CometEncoding.validatorSetHash(v);
    }

    function voteSignBytes(T.HeaderSubmission calldata sub, uint256 i)
        external
        pure
        returns (bytes memory)
    {
        return CometEncoding.voteSignBytes(sub, i);
    }

    function merkleRoot(bytes32[] calldata leaves) external pure returns (bytes32) {
        return CometEncoding.merkleRoot(leaves);
    }

    function varint(uint256 v) external pure returns (bytes memory) {
        return CometEncoding.varint(v);
    }
}

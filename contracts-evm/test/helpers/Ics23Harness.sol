// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Ics23 } from "../../src/libraries/Ics23.sol";

/// @dev Exposes the internal library to tests with calldata arguments.
contract Ics23Harness {
    function verify(
        Ics23.WasmProof calldata p,
        bytes32 appHash,
        bytes memory key,
        bytes memory value
    ) external pure {
        Ics23.verifyWasmMembership(p, appHash, key, value);
    }

    function calculate(Ics23.ExistenceProof calldata ep, bool iavl)
        external
        pure
        returns (bytes32)
    {
        return Ics23.calculate(ep, iavl);
    }
}

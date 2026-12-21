// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @notice Read side of a light client of the Neutron chain.
interface ILightClient {
    /// @notice The app hash of the finalized header at `height`. MUST revert if the client is
    /// frozen or no header is finalized at that height.
    function finalizedAppHash(uint64 height) external view returns (bytes32);
}

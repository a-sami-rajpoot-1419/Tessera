// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @notice A cross-chain message (SPEC §4.3).
struct Message {
    uint8 version;
    bytes32 srcDomain;
    bytes32 srcApp;
    uint64 nonce;
    bytes32 dstDomain;
    bytes32 dstApp;
    bytes payload;
}

/// @title MessageLib
/// @notice Message identity and encoding rules from SPEC §4.
library MessageLib {
    uint8 internal constant VERSION = 1;
    uint256 internal constant MAX_PAYLOAD = 1024;

    /// @notice messageId = keccak256(abi.encode(version, srcDomain, srcApp, nonce, dstDomain,
    /// dstApp, keccak256(payload))). The payload is hashed first so the preimage is a fixed
    /// 224 bytes on every implementation.
    function id(Message memory m) internal pure returns (bytes32) {
        return keccak256(
            abi.encode(
                m.version,
                m.srcDomain,
                m.srcApp,
                m.nonce,
                m.dstDomain,
                m.dstApp,
                keccak256(m.payload)
            )
        );
    }

    /// @notice An EVM address as a 32-byte application address (SPEC §4.2).
    function toBytes32(address a) internal pure returns (bytes32) {
        return bytes32(uint256(uint160(a)));
    }
}

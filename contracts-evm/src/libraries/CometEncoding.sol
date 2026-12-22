// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { ITendermintLightClient as T } from "../interfaces/ITendermintLightClient.sol";

/// @title CometBFT v0.38 hashing and sign-bytes encodings (SPEC §6.3)
/// @notice Byte-for-byte conformance is tested against fixtures produced with CometBFT's own Go
/// types (tools/fixturegen): header hashes, validator-set hashes and vote sign-bytes.
library CometEncoding {
    /// @dev RFC 6962 leaf: sha256(0x00 ‖ x).
    function leafHash(bytes memory x) internal pure returns (bytes32) {
        return sha256(abi.encodePacked(uint8(0), x));
    }

    /// @dev RFC 6962 inner node: sha256(0x01 ‖ l ‖ r).
    function innerHash(bytes32 l, bytes32 r) internal pure returns (bytes32) {
        return sha256(abi.encodePacked(uint8(1), l, r));
    }

    /// @notice RFC 6962 Merkle root over leaf hashes, split at the largest power of two below n.
    function merkleRoot(bytes32[] memory leaves) internal pure returns (bytes32) {
        if (leaves.length == 0) return sha256("");
        return _root(leaves, 0, leaves.length);
    }

    /// @notice CometBFT `Header.Hash()`.
    function headerHash(T.Header calldata h) internal pure returns (bytes32) {
        bytes32[] memory l = new bytes32[](14);
        l[0] = h.otherLeaves[0]; // version
        l[1] = leafHash(_bytesField(0x0a, h.chainId)); // StringValue
        l[2] = leafHash(_varintField(0x08, h.height)); // Int64Value
        l[3] = leafHash(timestamp(h.timeSeconds, h.timeNanos)); // google.protobuf.Timestamp
        l[4] = h.otherLeaves[1]; // last_block_id
        l[5] = h.otherLeaves[2]; // last_commit_hash
        l[6] = h.otherLeaves[3]; // data_hash
        l[7] = leafHash(abi.encodePacked(hex"0a20", h.validatorsHash)); // BytesValue
        l[8] = leafHash(abi.encodePacked(hex"0a20", h.nextValidatorsHash)); // BytesValue
        l[9] = h.otherLeaves[4]; // consensus_hash
        l[10] = leafHash(abi.encodePacked(hex"0a20", h.appHash)); // BytesValue
        l[11] = h.otherLeaves[5]; // last_results_hash
        l[12] = h.otherLeaves[6]; // evidence_hash
        l[13] = h.otherLeaves[7]; // proposer_address
        return _root(l, 0, 14);
    }

    /// @notice CometBFT `ValidatorSet.Hash()`: leaves are `SimpleValidator` protobuf encodings,
    /// `0x0a 0x22 0x0a 0x20 ‖ pubkey ‖ 0x10 ‖ varint(power)`.
    function validatorSetHash(T.Validator[] calldata vals) internal pure returns (bytes32) {
        bytes32[] memory l = new bytes32[](vals.length);
        for (uint256 i = 0; i < vals.length; ++i) {
            l[i] = leafHash(
                abi.encodePacked(hex"0a220a20", vals[i].pubKey, _varintField(0x10, vals[i].power))
            );
        }
        return merkleRoot(l);
    }

    /// @notice Varint-length-prefixed `CanonicalVote` for a precommit (CometBFT
    /// `types.VoteSignBytes`). Zero-valued scalars are omitted, as protobuf does; the
    /// non-nullable timestamp and part-set header are always present.
    function voteSignBytes(T.HeaderSubmission calldata sub, uint256 index)
        internal
        pure
        returns (bytes memory)
    {
        T.CommitSig calldata cs = sub.commit.signatures[index];
        bytes memory body = abi.encodePacked(
            hex"0802", // type = SIGNED_MSG_TYPE_PRECOMMIT
            hex"11",
            _le64(sub.header.height), // sfixed64
            sub.commit.round == 0 ? bytes("") : abi.encodePacked(hex"19", _le64(sub.commit.round)),
            _bytesField(0x22, _canonicalBlockId(sub.commit)),
            _message(0x2a, timestamp(cs.timeSeconds, cs.timeNanos)),
            _bytesField(0x32, sub.header.chainId)
        );
        return abi.encodePacked(varint(body.length), body);
    }

    /// @dev `CanonicalBlockID{hash, part_set_header{total, hash}}`.
    function _canonicalBlockId(T.Commit calldata c) private pure returns (bytes memory) {
        bytes memory partSetHeader =
            abi.encodePacked(_varintField(0x08, c.partsTotal), hex"1220", c.partsHash);
        return abi.encodePacked(hex"0a20", c.blockHash, _message(0x12, partSetHeader));
    }

    /// @notice `google.protobuf.Timestamp` encoding.
    function timestamp(uint64 secs, uint32 nanos) internal pure returns (bytes memory) {
        return abi.encodePacked(_varintField(0x08, secs), _varintField(0x10, nanos));
    }

    /// @notice Protobuf base-128 varint.
    function varint(uint256 v) internal pure returns (bytes memory out) {
        out = new bytes(10);
        uint256 n;
        while (v >= 0x80) {
            out[n++] = bytes1(uint8(v & 0x7f) | 0x80);
            v >>= 7;
        }
        out[n++] = bytes1(uint8(v));
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            mstore(out, n)
        }
    }

    function _root(bytes32[] memory l, uint256 start, uint256 n) private pure returns (bytes32) {
        if (n == 1) return l[start];
        uint256 k = 1;
        while (k * 2 < n) k *= 2;
        return innerHash(_root(l, start, k), _root(l, start + k, n - k));
    }

    /// @dev A varint field, omitted when zero (proto3).
    function _varintField(uint8 tag, uint256 v) private pure returns (bytes memory) {
        if (v == 0) return "";
        return abi.encodePacked(tag, varint(v));
    }

    /// @dev A length-delimited field. Proto3 omits empty ones, but the fields passed here are
    /// never empty: the chain ID is checked against the client's non-empty chain ID first, and a
    /// block ID always carries its hash.
    function _bytesField(uint8 tag, bytes memory v) private pure returns (bytes memory) {
        return abi.encodePacked(tag, varint(v.length), v);
    }

    /// @dev A non-nullable embedded message (gogoproto `nullable = false`): always emitted,
    /// even when its encoding is empty.
    function _message(uint8 tag, bytes memory v) private pure returns (bytes memory) {
        return abi.encodePacked(tag, varint(v.length), v);
    }

    function _le64(uint64 v) private pure returns (bytes8) {
        uint64 r = 0;
        for (uint256 i = 0; i < 8; ++i) {
            r = (r << 8) | ((v >> (8 * i)) & 0xff);
        }
        return bytes8(r);
    }
}

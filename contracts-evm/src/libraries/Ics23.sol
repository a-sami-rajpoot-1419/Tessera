// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @title Ics23
/// @notice Verifies that a raw key/value is in Neutron's `wasm` store, committed to by a
/// CometBFT app hash (SPEC §6.7). It mirrors cosmos/ics23 v0.11.0 `ExistenceProof.Verify` for
/// IavlSpec (store proof) followed by TendermintSpec (multistore proof), including
/// `validateIavlOps`. Hash, prehash and length ops are fixed by the specs, so the proof carries
/// only the variable parts: key, value, leaf prefix and inner ops. The relayer refuses to
/// convert a proof whose ops differ from the spec.
library Ics23 {
    struct InnerOp {
        bytes prefix;
        bytes suffix;
    }

    struct ExistenceProof {
        bytes key;
        bytes value;
        bytes leafPrefix;
        InnerOp[] path;
    }

    /// @notice Proof that `iavl.key` → `iavl.value` is in the wasm store, and that the wasm
    /// store root is in the multistore under "wasm".
    struct WasmProof {
        ExistenceProof iavl;
        ExistenceProof multistore;
    }

    uint256 internal constant MAX_DEPTH = 128; // ics23 default when spec.MaxDepth == 0
    uint256 internal constant IAVL_CHILD_SIZE = 33;
    uint256 internal constant IAVL_MIN_PREFIX = 4;
    uint256 internal constant IAVL_MAX_PREFIX = 12;
    uint256 internal constant TM_CHILD_SIZE = 32;
    uint256 internal constant TM_MIN_PREFIX = 1;
    uint256 internal constant TM_MAX_PREFIX = 1;

    error KeyMismatch();
    error ValueMismatch();
    error EmptyKeyOrValue();
    error BadLeafPrefix();
    error BadInnerOp(uint256 layer);
    error PathTooLong();
    error StoreKeyMismatch();
    error RootMismatch();

    /// @notice Reverts unless the proof shows `key` → `value` in the wasm store under `appHash`.
    function verifyWasmMembership(
        WasmProof calldata p,
        bytes32 appHash,
        bytes memory key,
        bytes memory value
    ) internal pure {
        if (keccak256(p.iavl.key) != keccak256(key)) revert KeyMismatch();
        if (keccak256(p.iavl.value) != keccak256(value)) revert ValueMismatch();
        bytes32 storeRoot = calculate(p.iavl, true);

        if (keccak256(p.multistore.key) != keccak256("wasm")) revert StoreKeyMismatch();
        if (p.multistore.value.length != 32 || bytes32(p.multistore.value) != storeRoot) {
            revert ValueMismatch();
        }
        if (calculate(p.multistore, false) != appHash) revert RootMismatch();
    }

    /// @notice Root of an existence proof after checking it against IavlSpec (`iavl`) or
    /// TendermintSpec.
    function calculate(ExistenceProof calldata ep, bool iavl) internal pure returns (bytes32) {
        if (ep.key.length == 0 || ep.value.length == 0) revert EmptyKeyOrValue();
        bytes calldata lp = ep.leafPrefix;
        if (lp.length == 0 || lp[0] != 0x00) revert BadLeafPrefix();
        if (iavl && !_validIavlOps(lp, 0)) revert BadLeafPrefix();
        if (ep.path.length > MAX_DEPTH) revert PathTooLong();

        // Leaf: hash(prefix ‖ varint(len(key)) ‖ key ‖ varint(32) ‖ sha256(value)).
        bytes32 res = sha256(
            abi.encodePacked(lp, _uvarint(ep.key.length), ep.key, uint8(32), sha256(ep.value))
        );

        uint256 childSize = iavl ? IAVL_CHILD_SIZE : TM_CHILD_SIZE;
        uint256 minPrefix = iavl ? IAVL_MIN_PREFIX : TM_MIN_PREFIX;
        // One left child may precede ours in the prefix: (len(childOrder) - 1) * childSize.
        uint256 maxPrefix = (iavl ? IAVL_MAX_PREFIX : TM_MAX_PREFIX) + childSize;
        for (uint256 i = 0; i < ep.path.length; i++) {
            InnerOp calldata op = ep.path[i];
            bytes calldata pre = op.prefix;
            if (
                pre.length < minPrefix || pre.length > maxPrefix || pre[0] == 0x00
                    || op.suffix.length % childSize != 0
            ) revert BadInnerOp(i + 1);
            if (iavl && !_validIavlOps(pre, i + 1)) revert BadInnerOp(i + 1);
            res = sha256(abi.encodePacked(pre, res, op.suffix));
        }
        return res;
    }

    /// @dev ics23 `validateIavlOps`: the prefix starts with three non-negative zigzag varints
    /// (height, size, version), height >= layer, followed by nothing for the leaf, or by 1 or 34
    /// bytes for an inner node (its length-prefixed left sibling, if any, and our length byte).
    function _validIavlOps(bytes calldata prefix, uint256 layer) private pure returns (bool) {
        uint256 pos = 0;
        for (uint256 k = 0; k < 3; k++) {
            (bool ok, uint256 ux, uint256 next) = _readUvarint(prefix, pos);
            if (!ok || ux & 1 == 1) return false; // zigzag odd = negative
            if (k == 0 && (ux >> 1) < layer) return false;
            pos = next;
        }
        uint256 rest = prefix.length - pos;
        return layer == 0 ? rest == 0 : (rest == 1 || rest == 34);
    }

    /// @dev Go `binary.ReadUvarint`: at most 10 bytes; the 10th byte may only be 0 or 1.
    function _readUvarint(bytes calldata b, uint256 pos)
        private
        pure
        returns (bool ok, uint256 x, uint256 next)
    {
        uint256 s = 0;
        for (uint256 i = 0; i < 10; i++) {
            if (pos + i >= b.length) return (false, 0, 0);
            uint8 c = uint8(b[pos + i]);
            if (c < 0x80) {
                if (i == 9 && c > 1) return (false, 0, 0);
                return (true, x | (uint256(c) << s), pos + i + 1);
            }
            x |= uint256(c & 0x7f) << s;
            s += 7;
        }
        return (false, 0, 0);
    }

    /// @dev Protobuf varint encoding of a length.
    function _uvarint(uint256 v) private pure returns (bytes memory out) {
        out = new bytes(10);
        uint256 n = 0;
        while (v >= 0x80) {
            out[n++] = bytes1(uint8(v & 0x7f) | 0x80);
            v >>= 7;
        }
        out[n++] = bytes1(uint8(v));
        // Shrinks the length of a buffer allocated just above; nothing else aliases it.
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            mstore(out, n)
        }
    }
}

// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Sha512 } from "./Sha512.sol";

/// @title Ed25519 signature verification with ZIP-215 rules (SPEC §6.5)
/// @notice Accepts exactly the signatures CometBFT v0.38 accepts (curve25519-voi, ZIP-215):
/// non-canonical encodings of A and R are accepted, S must be below the group order, and the
/// check is cofactored: [8]([S]B − [k]A − R) = O. A stricter verifier would let a challenger
/// slash an honest relayer; a looser one would let a forged header survive a challenge.
/// @dev Written from RFC 8032 and ZIP-215. Points use extended twisted Edwards coordinates
/// (Hisil–Wong–Carter–Dawson 2008), whose addition is complete for a = −1, so small-order
/// and
/// mixed-order points need no special cases. No inversion is needed: the identity check is
/// projective. Conformance: test-vectors/ed25519.json (ZIP-215, Wycheproof, C2SP, speccheck
/// and generated cases), expected results produced by CometBFT's own verifier.
// Curve constants are exact 256-bit values from RFC 8032.
// slither-disable-next-line too-many-digits
library Ed25519 {
    /// @dev Field prime 2^255 − 19.
    uint256 internal constant P =
        0x7fffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffed;
    /// @dev Prime group order ℓ = 2^252 + 27742317777372353535851937790883648493.
    uint256 internal constant L =
        0x1000000000000000000000000000000014def9dea2f79cd65812631a5cf5d3ed;
    /// @dev Curve constant d = −121665/121666 mod p.
    uint256 internal constant D =
        0x52036cee2b6ffe738cc740797779e89800700a4d4141d8ab75eb4dca135978a3;
    /// @dev 2d mod p, used by the addition formula (a literal so assembly can read it).
    uint256 internal constant D2 =
        0x2406d9dc56dffce7198e80f2eef3d13000e0149a8283b156ebd69b9426b2f159;
    /// @dev sqrt(−1) mod p = 2^((p−1)/4).
    uint256 internal constant SQRT_M1 =
        0x2b8324804fc1df0b2b4d00993dfbd7a72f431806ad2fe478c4ee1b274a0ea0b0;
    /// @dev Base point B.
    uint256 internal constant BX =
        0x216936d3cd6e53fec0a4e231fdd6dc5c692cc7609525a7b2c9562d608f25d51a;
    uint256 internal constant BY =
        0x6666666666666666666666666666666666666666666666666666666666666658;
    /// @dev 2^256 mod ℓ, to reduce the 512-bit hash.
    uint256 private constant R256 = (type(uint256).max % L) + 1;
    /// @dev (p − 5) / 8, the square-root exponent.
    uint256 private constant SQRT_EXP = (P - 5) / 8;

    /// @param pubKey A, the 32-byte encoded public key.
    /// @param sig R ‖ S, 64 bytes. Any other length is invalid.
    /// @param message The signed bytes.
    function verify(bytes32 pubKey, bytes memory sig, bytes memory message)
        internal
        view
        returns (bool)
    {
        if (sig.length != 64) return false;
        bytes32 rBytes;
        bytes32 sBytes;
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            rBytes := mload(add(sig, 32))
            sBytes := mload(add(sig, 64))
        }
        uint256 s = _le(uint256(sBytes));
        if (s >= L) return false;

        uint256[4] memory negA;
        uint256[4] memory negR;
        {
            (bool okA, uint256 ax, uint256 ay) = decompress(pubKey);
            if (!okA) return false;
            (bool okR, uint256 rx, uint256 ry) = decompress(rBytes);
            if (!okR) return false;
            negA = _affine((P - ax) % P, ay);
            negR = _affine((P - rx) % P, ry);
        }
        // k = SHA-512(R ‖ A ‖ M) as a little-endian 512-bit integer, mod ℓ. R and A are
        // hashed
        // as given, not re-encoded, so non-canonical encodings hash as the signer used them.
        (bytes32 h0, bytes32 h1) = Sha512.hash(abi.encodePacked(rBytes, pubKey, message));
        uint256 k = addmod(mulmod(_le(uint256(h1)), R256, L), _le(uint256(h0)), L);
        return _cofactoredCheck(s, k, negA, negR);
    }

    /// @notice Decodes a point with ZIP-215 rules: y may be ≥ p (reduced), and x = 0 with the
    /// sign bit set decodes to x = 0. Fails only when no x satisfies the curve equation.
    function decompress(bytes32 encoded) internal view returns (bool ok, uint256 x, uint256 y) {
        uint256 v = _le(uint256(encoded));
        uint256 sign = v >> 255;
        y = v & ((1 << 255) - 1);
        if (y >= P) y -= P;
        uint256 yy = mulmod(y, y, P);
        uint256 u = addmod(yy, P - 1, P);
        uint256 w = addmod(mulmod(D, yy, P), 1, P);
        // x = u·w^3·(u·w^7)^((p−5)/8) (RFC 8032 §5.1.3)
        uint256 w3 = mulmod(mulmod(w, w, P), w, P);
        uint256 w7 = mulmod(mulmod(w3, w3, P), w, P);
        x = mulmod(mulmod(u, w3, P), _expmod(mulmod(u, w7, P), SQRT_EXP), P);
        uint256 wxx = mulmod(w, mulmod(x, x, P), P);
        if (wxx != u) {
            if (wxx != (P - u) % P) return (false, 0, 0);
            x = mulmod(x, SQRT_M1, P);
        }
        if ((x & 1) != sign) x = (P - x) % P;
        ok = true;
    }

    /// @dev Checks [8]([s]B + [k](−A) + (−R)) = O with a joint double-and-add over s and k.
    function _cofactoredCheck(uint256 s, uint256 k, uint256[4] memory negA, uint256[4] memory negR)
        private
        pure
        returns (bool)
    {
        uint256[4] memory b = _affine(BX, BY);
        uint256[4] memory bNegA;
        (bNegA[0], bNegA[1], bNegA[2], bNegA[3]) = _add(b[0], b[1], b[2], b[3], negA);
        (uint256 x, uint256 y, uint256 z, uint256 t) = (0, 1, 1, 0);
        // s, k < ℓ < 2^253.
        for (uint256 i = 253; i != 0;) {
            unchecked {
                --i;
            }
            (x, y, z, t) = _double(x, y, z);
            uint256 bits = ((s >> i) & 1) | (((k >> i) & 1) << 1);
            if (bits == 1) (x, y, z, t) = _add(x, y, z, t, b);
            else if (bits == 2) (x, y, z, t) = _add(x, y, z, t, negA);
            else if (bits == 3) (x, y, z, t) = _add(x, y, z, t, bNegA);
        }
        (x, y, z, t) = _add(x, y, z, t, negR);
        (x, y, z,) = _double(x, y, z);
        (x, y, z,) = _double(x, y, z);
        (x, y, z,) = _double(x, y, z);
        return x == 0 && y == z;
    }

    function _affine(uint256 x, uint256 y) private pure returns (uint256[4] memory pt) {
        pt[0] = x;
        pt[1] = y;
        pt[2] = 1;
        pt[3] = mulmod(x, y, P);
    }

    /// @dev add-2008-hwcd-3 for a = −1 (complete). Assembly keeps the stack shallow; every
    /// input is already reduced mod p.
    function _add(uint256 x1, uint256 y1, uint256 z1, uint256 t1, uint256[4] memory q)
        private
        pure
        returns (uint256 x3, uint256 y3, uint256 z3, uint256 t3)
    {
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            {
                let qx := mload(q)
                let qy := mload(add(q, 32))
                x3 := mulmod(addmod(y1, sub(P, x1), P), addmod(qy, sub(P, qx), P), P) // A
                y3 := mulmod(addmod(y1, x1, P), addmod(qy, qx, P), P) // B
            }
            z3 := mulmod(mulmod(t1, D2, P), mload(add(q, 96)), P) // C
            t3 := mulmod(add(z1, z1), mload(add(q, 64)), P) // D
            x1 := addmod(y3, sub(P, x3), P) // E = B − A
            y1 := addmod(y3, x3, P) // H = B + A
            z1 := addmod(t3, sub(P, z3), P) // F = D − C
            t1 := addmod(t3, z3, P) // G = D + C
            x3 := mulmod(x1, z1, P)
            y3 := mulmod(t1, y1, P)
            z3 := mulmod(z1, t1, P)
            t3 := mulmod(x1, y1, P)
        }
    }

    /// @dev dbl-2008-hwcd for a = −1 (complete for this curve).
    function _double(uint256 x1, uint256 y1, uint256 z1)
        private
        pure
        returns (uint256 x3, uint256 y3, uint256 z3, uint256 t3)
    {
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            let a := mulmod(x1, x1, P)
            let b := mulmod(y1, y1, P)
            let e := addmod(x1, y1, P)
            let h := addmod(a, b, P)
            e := addmod(mulmod(e, e, P), sub(P, h), P) // E = (X+Y)² − A − B
            h := sub(P, h) // H = −A − B
            let g := addmod(b, sub(P, a), P) // G = B − A
            let f := addmod(g, sub(P, mulmod(2, mulmod(z1, z1, P), P)), P) // F = G − 2Z²
            x3 := mulmod(e, f, P)
            y3 := mulmod(g, h, P)
            z3 := mulmod(f, g, P)
            t3 := mulmod(e, h, P)
        }
    }

    /// @dev base^exponent mod p with the modexp precompile (EIP-198).
    function _expmod(uint256 base, uint256 exponent) private view returns (uint256 result) {
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            let ptr := mload(0x40)
            mstore(ptr, 32)
            mstore(add(ptr, 32), 32)
            mstore(add(ptr, 64), 32)
            mstore(add(ptr, 96), base)
            mstore(add(ptr, 128), exponent)
            mstore(add(ptr, 160), P)
            if iszero(staticcall(gas(), 0x05, ptr, 192, ptr, 32)) { revert(0, 0) }
            result := mload(ptr)
        }
    }

    /// @dev Reverses the byte order of a word: Ed25519 encodings are little-endian.
    // slither-disable-next-line too-many-digits
    function _le(uint256 v) private pure returns (uint256) {
        v = ((v >> 8) & 0x00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff)
            | ((v & 0x00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff00ff) << 8);
        v = ((v >> 16) & 0x0000ffff0000ffff0000ffff0000ffff0000ffff0000ffff0000ffff0000ffff)
            | ((v & 0x0000ffff0000ffff0000ffff0000ffff0000ffff0000ffff0000ffff0000ffff) << 16);
        v = ((v >> 32) & 0x00000000ffffffff00000000ffffffff00000000ffffffff00000000ffffffff)
            | ((v & 0x00000000ffffffff00000000ffffffff00000000ffffffff00000000ffffffff) << 32);
        v = ((v >> 64) & 0x0000000000000000ffffffffffffffff0000000000000000ffffffffffffffff)
            | ((v & 0x0000000000000000ffffffffffffffff0000000000000000ffffffffffffffff) << 64);
        return (v >> 128) | (v << 128);
    }
}

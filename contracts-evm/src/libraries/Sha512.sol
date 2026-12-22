// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @title SHA-512 (FIPS 180-4)
/// @notice EVM has no SHA-512 precompile; Ed25519 needs it for k = SHA-512(R ‖ A ‖ M).
/// @dev Conformance: test-vectors/ed25519.json `sha512` cases, generated with Go crypto/sha512.
library Sha512 {
    /// @return first Digest bytes 0..31.
    /// @return second Digest bytes 32..63.
    function hash(bytes memory data) internal pure returns (bytes32 first, bytes32 second) {
        uint64[8] memory st = [
            uint64(0x6a09e667f3bcc908),
            0xbb67ae8584caa73b,
            0x3c6ef372fe94f82b,
            0xa54ff53a5f1d36f1,
            0x510e527fade682d1,
            0x9b05688c2b3e6c1f,
            0x1f83d9abfb41bd6b,
            0x5be0cd19137e2179
        ];
        bytes memory padded = _pad(data);
        // Message schedule: every word is written before it is read, in _compress.
        // slither-disable-next-line uninitialized-local
        uint64[80] memory w;
        uint64[80] memory k = _constants();
        for (uint256 off = 0; off < padded.length; off += 128) {
            _compress(st, w, k, padded, off);
        }
        first = bytes32(
            (uint256(st[0]) << 192) | (uint256(st[1]) << 128) | (uint256(st[2]) << 64) | st[3]
        );
        second = bytes32(
            (uint256(st[4]) << 192) | (uint256(st[5]) << 128) | (uint256(st[6]) << 64) | st[7]
        );
    }

    /// @dev Message ‖ 0x80 ‖ zeros ‖ 128-bit big-endian bit length, to a multiple of 128
    /// bytes.
    function _pad(bytes memory data) private pure returns (bytes memory padded) {
        uint256 len = data.length;
        // Rounds len + 17 up to a multiple of 128; the division is intended to truncate.
        // slither-disable-next-line divide-before-multiply
        padded = new bytes(((len + 17 + 127) / 128) * 128);
        // slither-disable-next-line assembly
        assembly ("memory-safe") {
            mcopy(add(padded, 32), add(data, 32), len)
        }
        padded[len] = 0x80;
        uint256 bits = len * 8;
        uint256 end = padded.length;
        for (uint256 i = 0; i < 16 && bits != 0; ++i) {
            padded[end - 1 - i] = bytes1(uint8(bits));
            bits >>= 8;
        }
    }

    function _compress(
        uint64[8] memory st,
        uint64[80] memory w,
        uint64[80] memory k,
        bytes memory padded,
        uint256 off
    ) private pure {
        unchecked {
            for (uint256 t = 0; t < 16; ++t) {
                uint256 word;
                // slither-disable-next-line assembly
                assembly ("memory-safe") {
                    word := shr(192, mload(add(add(add(padded, 32), off), mul(t, 8))))
                }
                w[t] = uint64(word); // word < 2^64: shr(192, ...) leaves 64 bits
            }
            for (uint256 t = 16; t < 80; ++t) {
                uint64 x = w[t - 15];
                uint64 y = w[t - 2];
                uint64 s0 = _rotr(x, 1) ^ _rotr(x, 8) ^ (x >> 7);
                uint64 s1 = _rotr(y, 19) ^ _rotr(y, 61) ^ (y >> 6);
                w[t] = s1 + w[t - 7] + s0 + w[t - 16];
            }
            uint64 a = st[0];
            uint64 b = st[1];
            uint64 c = st[2];
            uint64 d = st[3];
            uint64 e = st[4];
            uint64 f = st[5];
            uint64 g = st[6];
            uint64 h = st[7];
            for (uint256 t = 0; t < 80; ++t) {
                uint64 t1 = h + (_rotr(e, 14) ^ _rotr(e, 18) ^ _rotr(e, 41)) + ((e & f) ^ (~e & g))
                    + k[t] + w[t];
                uint64 t2 =
                    (_rotr(a, 28) ^ _rotr(a, 34) ^ _rotr(a, 39)) + ((a & b) ^ (a & c) ^ (b & c));
                h = g;
                g = f;
                f = e;
                e = d + t1;
                d = c;
                c = b;
                b = a;
                a = t1 + t2;
            }
            st[0] += a;
            st[1] += b;
            st[2] += c;
            st[3] += d;
            st[4] += e;
            st[5] += f;
            st[6] += g;
            st[7] += h;
        }
    }

    function _rotr(uint64 x, uint256 n) private pure returns (uint64) {
        unchecked {
            return (x >> n) | (x << uint64(64 - n));
        }
    }

    function _constants() private pure returns (uint64[80] memory) {
        return [
            uint64(0x428a2f98d728ae22),
            0x7137449123ef65cd,
            0xb5c0fbcfec4d3b2f,
            0xe9b5dba58189dbbc,
            0x3956c25bf348b538,
            0x59f111f1b605d019,
            0x923f82a4af194f9b,
            0xab1c5ed5da6d8118,
            0xd807aa98a3030242,
            0x12835b0145706fbe,
            0x243185be4ee4b28c,
            0x550c7dc3d5ffb4e2,
            0x72be5d74f27b896f,
            0x80deb1fe3b1696b1,
            0x9bdc06a725c71235,
            0xc19bf174cf692694,
            0xe49b69c19ef14ad2,
            0xefbe4786384f25e3,
            0x0fc19dc68b8cd5b5,
            0x240ca1cc77ac9c65,
            0x2de92c6f592b0275,
            0x4a7484aa6ea6e483,
            0x5cb0a9dcbd41fbd4,
            0x76f988da831153b5,
            0x983e5152ee66dfab,
            0xa831c66d2db43210,
            0xb00327c898fb213f,
            0xbf597fc7beef0ee4,
            0xc6e00bf33da88fc2,
            0xd5a79147930aa725,
            0x06ca6351e003826f,
            0x142929670a0e6e70,
            0x27b70a8546d22ffc,
            0x2e1b21385c26c926,
            0x4d2c6dfc5ac42aed,
            0x53380d139d95b3df,
            0x650a73548baf63de,
            0x766a0abb3c77b2a8,
            0x81c2c92e47edaee6,
            0x92722c851482353b,
            0xa2bfe8a14cf10364,
            0xa81a664bbc423001,
            0xc24b8b70d0f89791,
            0xc76c51a30654be30,
            0xd192e819d6ef5218,
            0xd69906245565a910,
            0xf40e35855771202a,
            0x106aa07032bbd1b8,
            0x19a4c116b8d2d0c8,
            0x1e376c085141ab53,
            0x2748774cdf8eeb99,
            0x34b0bcb5e19b48a8,
            0x391c0cb3c5c95a63,
            0x4ed8aa4ae3418acb,
            0x5b9cca4f7763e373,
            0x682e6ff3d6b2b8a3,
            0x748f82ee5defb2fc,
            0x78a5636f43172f60,
            0x84c87814a1f0ab72,
            0x8cc702081a6439ec,
            0x90befffa23631e28,
            0xa4506cebde82bde9,
            0xbef9a3f7b2c67915,
            0xc67178f2e372532b,
            0xca273eceea26619c,
            0xd186b8c721c0c207,
            0xeada7dd6cde0eb1e,
            0xf57d4f7fee6ed178,
            0x06f067aa72176fba,
            0x0a637dc5a2c898a6,
            0x113f9804bef90dae,
            0x1b710b35131c471b,
            0x28db77f523047d84,
            0x32caab7b40c72493,
            0x3c9ebe0a15c9bebc,
            0x431d67c49c100d4c,
            0x4cc5d4becb3e42b6,
            0x597f299cfc657e2a,
            0x5fcb6fab3ad6faec,
            0x6c44198c4a475817
        ];
    }
}

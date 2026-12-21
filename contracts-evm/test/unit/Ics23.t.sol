// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { Ics23 } from "../../src/libraries/Ics23.sol";
import { Ics23Harness } from "../helpers/Ics23Harness.sol";
import { Fixtures } from "../helpers/Fixtures.sol";

/// @notice Ics23 against a real Neutron v11.1.0 devnet proof that the reference Go ics23
/// v0.11.0 accepted when the fixture was recorded (tools/fixturegen wasmproof).
contract Ics23Test is Test {
    Ics23Harness internal h;

    function setUp() public {
        h = new Ics23Harness();
    }

    function _load() internal view returns (Fixtures.WasmProofFixture memory) {
        return Fixtures.wasmProof("test/fixtures/ics23/probe-rawkey.json");
    }

    function test_realProofVerifies() public view {
        Fixtures.WasmProofFixture memory f = _load();
        h.verify(f.proof, f.appHash, f.key, f.value);
    }

    function test_wrongAppHash() public {
        Fixtures.WasmProofFixture memory f = _load();
        vm.expectRevert(Ics23.RootMismatch.selector);
        h.verify(f.proof, bytes32(uint256(f.appHash) ^ 1), f.key, f.value);
    }

    function test_wrongKey() public {
        Fixtures.WasmProofFixture memory f = _load();
        bytes memory k = f.key;
        k[k.length - 1] ^= 0x01;
        vm.expectRevert(Ics23.KeyMismatch.selector);
        h.verify(f.proof, f.appHash, k, f.value);
    }

    function test_wrongValue() public {
        Fixtures.WasmProofFixture memory f = _load();
        vm.expectRevert(Ics23.ValueMismatch.selector);
        h.verify(f.proof, f.appHash, f.key, hex"02");
    }

    function test_tamperedKeyInProofChangesStoreRoot() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.key[5] ^= 0x01;
        bytes memory k = f.proof.iavl.key;
        // A different leaf gives a different store root, so the multistore value no longer matches.
        vm.expectRevert(Ics23.ValueMismatch.selector);
        h.verify(f.proof, f.appHash, k, f.value);
    }

    function test_multistoreKeyMustBeWasm() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.multistore.key = "bank";
        vm.expectRevert(Ics23.StoreKeyMismatch.selector);
        h.verify(f.proof, f.appHash, f.key, f.value);
    }

    function test_multistoreValueMustBeStoreRoot() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.multistore.value[0] ^= 0x01;
        vm.expectRevert(Ics23.ValueMismatch.selector);
        h.verify(f.proof, f.appHash, f.key, f.value);
    }

    function test_truncatedPath() public {
        Fixtures.WasmProofFixture memory f = _load();
        Ics23.InnerOp[] memory p = new Ics23.InnerOp[](f.proof.iavl.path.length - 1);
        for (uint256 i = 0; i < p.length; i++) {
            p[i] = f.proof.iavl.path[i];
        }
        f.proof.iavl.path = p;
        vm.expectRevert(Ics23.ValueMismatch.selector); // store root no longer matches
        h.verify(f.proof, f.appHash, f.key, f.value);
    }

    function test_emptyKeyOrValue() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.value = "";
        vm.expectRevert(Ics23.EmptyKeyOrValue.selector);
        h.calculate(f.proof.iavl, true);
    }

    // ── IavlSpec leaf rules
    // ─────────────────────────────────────────────────

    function test_leafPrefixMustStartWithZero() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.leafPrefix[0] = 0x02;
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    function test_leafPrefixEmpty() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.leafPrefix = "";
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    function test_leafPrefixTrailingBytes() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.leafPrefix = bytes.concat(f.proof.iavl.leafPrefix, hex"00");
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    function test_leafPrefixNegativeVarint() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.leafPrefix = hex"000101"; // size = zigzag(1) = -1
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    function test_leafPrefixTruncatedVarint() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.leafPrefix = hex"0002ae"; // version varint has its continuation bit set
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    function test_leafPrefixVarintOverflow() public {
        Fixtures.WasmProofFixture memory f = _load();
        // 10th byte > 1 overflows a uint64, as Go's ReadUvarint reports.
        f.proof.iavl.leafPrefix = hex"0002ffffffffffffffffff02";
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    function test_leafPrefixTenByteVarintAccepted() public view {
        Fixtures.WasmProofFixture memory f = _load();
        // A 10-byte varint whose last byte is 0 is valid for Go; only the root changes.
        Ics23.ExistenceProof memory ep = f.proof.iavl;
        ep.leafPrefix = hex"0002feffffffffffffffff00";
        h.calculate(ep, true);
    }

    function test_leafPrefixVarintTooLong() public {
        Fixtures.WasmProofFixture memory f = _load();
        // Ten continuation bytes: Go's ReadUvarint gives up before reading an 11th.
        f.proof.iavl.leafPrefix = hex"0002ffffffffffffffffffff00";
        vm.expectRevert(Ics23.BadLeafPrefix.selector);
        h.calculate(f.proof.iavl, true);
    }

    /// @notice Keys of 128 bytes or more take a two-byte length varint in the leaf hash.
    function test_longKeyLeafHash() public view {
        Fixtures.WasmProofFixture memory f = _load();
        Ics23.ExistenceProof memory ep;
        ep.key = new bytes(200);
        ep.key[0] = 0x03;
        ep.value = hex"01";
        ep.leafPrefix = f.proof.iavl.leafPrefix;
        bytes32 want =
            sha256(abi.encodePacked(ep.leafPrefix, hex"c801", ep.key, hex"20", sha256(ep.value)));
        assertEq(h.calculate(ep, true), want);
    }

    // ── IavlSpec inner rules
    // ────────────────────────────────────────────────

    function test_innerPrefixTooShort() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.path[0].prefix = hex"020202";
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.iavl, true);
    }

    function test_innerPrefixTooLong() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.path[0].prefix = new bytes(46);
        f.proof.iavl.path[0].prefix[0] = 0x02;
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.iavl, true);
    }

    function test_innerPrefixStartsWithLeafPrefix() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.path[0].prefix[0] = 0x00;
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.iavl, true);
    }

    function test_innerSuffixNotMultipleOfChildSize() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.path[0].suffix = bytes.concat(f.proof.iavl.path[0].suffix, hex"00");
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.iavl, true);
    }

    function test_innerHeightBelowLayer() public {
        Fixtures.WasmProofFixture memory f = _load();
        // Layer 2 with height zigzag(1) = 1 < 2.
        f.proof.iavl.path[1].prefix = hex"02040620";
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 2));
        h.calculate(f.proof.iavl, true);
    }

    function test_innerRestMustBeOneOr34() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.path[0].prefix = hex"0204062020";
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.iavl, true);
    }

    function test_pathTooLong() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.iavl.path = new Ics23.InnerOp[](129);
        vm.expectRevert(Ics23.PathTooLong.selector);
        h.calculate(f.proof.iavl, true);
    }

    // ── TendermintSpec inner rules
    // ──────────────────────────────────────────

    function test_tmInnerPrefixTooLong() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.multistore.path[0].prefix = bytes.concat(f.proof.multistore.path[0].prefix, hex"00");
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.multistore, false);
    }

    function test_tmInnerSuffixLength() public {
        Fixtures.WasmProofFixture memory f = _load();
        f.proof.multistore.path[0].suffix = hex"01";
        vm.expectRevert(abi.encodeWithSelector(Ics23.BadInnerOp.selector, 1));
        h.calculate(f.proof.multistore, false);
    }

    /// @notice Any single bit flip in any inner op is rejected.
    function testFuzz_bitFlipRejected(uint256 layer, uint256 pos, uint8 bit, bool suffix) public {
        Fixtures.WasmProofFixture memory f = _load();
        layer = bound(layer, 0, f.proof.iavl.path.length - 1);
        bytes memory b = suffix ? f.proof.iavl.path[layer].suffix : f.proof.iavl.path[layer].prefix;
        vm.assume(b.length > 0);
        pos = bound(pos, 0, b.length - 1);
        b[pos] = b[pos] ^ bytes1(uint8(1) << (bit % 8));
        vm.expectRevert();
        h.verify(f.proof, f.appHash, f.key, f.value);
    }
}

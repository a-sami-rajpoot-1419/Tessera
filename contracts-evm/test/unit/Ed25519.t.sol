// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test, console2 } from "forge-std/Test.sol";
import { Ed25519 } from "../../src/libraries/Ed25519.sol";
import { Ed25519Harness } from "../helpers/Ed25519Harness.sol";

/// @notice Conformance of the Solidity verifier with CometBFT's (SPEC §6.5). Every expected
/// result in test-vectors/ed25519.json comes from CometBFT's own verifier (tools/fixturegen).
contract Ed25519Test is Test {
    // Fields in alphabetical order: forge decodes JSON objects that way.
    struct Case {
        string comment;
        bytes msg;
        bytes32 pk;
        bool rfc8032_cofactorless;
        bytes sig;
        string source;
        bool valid;
    }

    struct ShaCase {
        bytes digest;
        bytes input;
    }

    string internal constant CASE_TYPE =
        "Case(string comment,bytes msg,bytes32 pk,bool rfc8032_cofactorless,bytes sig,string source,bool valid)";

    Ed25519Harness internal h;
    string internal json;

    function setUp() public {
        h = new Ed25519Harness();
        json = vm.readFile(string.concat(vm.projectRoot(), "/../test-vectors/ed25519.json"));
    }

    function test_curveConstants() public pure {
        uint256 p = Ed25519.P;
        // d·121666 ≡ −121665
        assertEq(addmod(mulmod(Ed25519.D, 121_666, p), 121_665, p), 0);
        assertEq(Ed25519.D2, mulmod(2, Ed25519.D, p));
        // sqrt(−1)^2 ≡ −1
        assertEq(mulmod(Ed25519.SQRT_M1, Ed25519.SQRT_M1, p), p - 1);
        // B on −x² + y² = 1 + d·x²·y²
        uint256 xx = mulmod(Ed25519.BX, Ed25519.BX, p);
        uint256 yy = mulmod(Ed25519.BY, Ed25519.BY, p);
        assertEq(addmod(yy, p - xx, p), addmod(1, mulmod(Ed25519.D, mulmod(xx, yy, p), p), p));
    }

    function test_decompressBasePoint() public view {
        // B encodes as 0x58 0x66 … 0x66 (y little-endian, x even).
        (bool ok, uint256 x, uint256 y) =
            h.decompress(0x5866666666666666666666666666666666666666666666666666666666666666);
        assertTrue(ok);
        assertEq(x, Ed25519.BX);
        assertEq(y, Ed25519.BY);
    }

    function test_sha512Vectors() public view {
        ShaCase[] memory cs = abi.decode(
            vm.parseJsonTypeArray(json, ".sha512", "ShaCase(bytes digest,bytes input)"), (ShaCase[])
        );
        assertGt(cs.length, 0);
        for (uint256 i = 0; i < cs.length; ++i) {
            assertEq(h.sha512(cs[i].input), cs[i].digest, string.concat("sha512 #", vm.toString(i)));
        }
    }

    function test_zip215Vectors() public view {
        _run("zip215");
    }

    function test_wycheproofVectors() public view {
        _run("wycheproof");
    }

    function test_c2spVectors() public view {
        _run("c2sp");
    }

    function test_speccheckVectors() public view {
        _run("speccheck");
    }

    function test_generatedVectors() public view {
        _run("generated");
    }

    /// @dev Cases where ZIP-215 and RFC 8032's cofactorless rule disagree must exist, or the
    /// vectors would not distinguish the rule this verifier is required to follow.
    function test_vectorsSeparateZip215FromCofactorless() public view {
        Case[] memory cs = _cases();
        uint256 separating;
        for (uint256 i = 0; i < cs.length; ++i) {
            if (cs[i].valid && !cs[i].rfc8032_cofactorless) ++separating;
        }
        assertGt(separating, 100);
    }

    function test_gasOneVerification() public {
        Case[] memory cs = _cases();
        for (uint256 i = 0; i < cs.length; ++i) {
            if (
                keccak256(bytes(cs[i].comment)) == keccak256("len128 valid")
                    && keccak256(bytes(cs[i].source)) == keccak256("generated")
            ) {
                // A CALL, so the figure is the whole transaction's (see FullVerify.t.sol).
                (bool ok, bytes memory ret) =
                    address(h).call(abi.encodeCall(h.verify, (cs[i].pk, cs[i].sig, cs[i].msg)));
                vm.snapshotGasLastCall("ed25519", "verify_128_byte_message");
                assertTrue(ok && abi.decode(ret, (bool)));
                return;
            }
        }
        revert("case not found");
    }

    /// @dev Typed parsing: an untyped parse would read a 32-byte message as bytes32.
    function _cases() internal view returns (Case[] memory) {
        return abi.decode(vm.parseJsonTypeArray(json, ".cases", CASE_TYPE), (Case[]));
    }

    /// @dev Starved of gas at every point up to the first modexp call, verification must revert
    /// rather than return a verdict computed from a failed precompile call.
    function test_outOfGasNeverYieldsAVerdict() public view {
        Case[] memory cs = _cases();
        Case memory c = cs[0];
        bytes memory call = abi.encodeCall(Ed25519Harness.verify, (c.pk, c.sig, c.msg));
        uint256 reverted;
        for (uint256 g = 1000; g < 30_000; g += 25) {
            (bool ok, bytes memory ret) = address(h).staticcall{ gas: g }(call);
            if (ok) assertEq(abi.decode(ret, (bool)), c.valid);
            else ++reverted;
        }
        assertGt(reverted, 0);
    }

    function _run(string memory source) internal view {
        Case[] memory cs = _cases();
        uint256 n;
        for (uint256 i = 0; i < cs.length; ++i) {
            if (keccak256(bytes(cs[i].source)) != keccak256(bytes(source))) continue;
            ++n;
            bool got = h.verify(cs[i].pk, cs[i].sig, cs[i].msg);
            if (got != cs[i].valid) {
                console2.log("mismatch", source, cs[i].comment);
                console2.logBytes32(cs[i].pk);
                console2.logBytes(cs[i].sig);
            }
            assertEq(got, cs[i].valid, string.concat(source, " ", cs[i].comment));
        }
        assertGt(n, 0);
        console2.log(source, "cases checked:", n);
    }
}

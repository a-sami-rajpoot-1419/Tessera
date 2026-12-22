// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { ITendermintLightClient as T } from "../../src/interfaces/ITendermintLightClient.sol";
import { CometEncoding } from "../../src/libraries/CometEncoding.sol";
import { Ed25519 } from "../../src/libraries/Ed25519.sol";
import { CometFixture } from "../helpers/CometFixture.sol";

/// @notice Benchmark baseline, never deployed: verify every Commit signature of a header in one
/// call, the alternative the optimistic client avoids (ADR 0003). Compared with
/// submitHeader + finalize per validator count in BENCHMARKS.md.
contract FullVerifyHarness {
    function verifyAll(T.HeaderSubmission calldata sub) external view returns (uint256 verified) {
        for (uint256 i = 0; i < sub.commit.signatures.length; ++i) {
            if (sub.commit.signatures[i].flag != 2) continue;
            bytes memory msg_ = CometEncoding.voteSignBytes(sub, i);
            require(
                Ed25519.verify(sub.validators[i].pubKey, sub.commit.signatures[i].signature, msg_),
                "invalid signature"
            );
            ++verified;
        }
    }
}

contract FullVerifyBench is Test {
    function test_gasFullVerification() public {
        FullVerifyHarness h = new FullVerifyHarness();
        string[6] memory ns = [
            "synthetic-adjacent-4",
            "synthetic-adjacent-10",
            "synthetic-adjacent-25",
            "synthetic-adjacent-50",
            "synthetic-adjacent-100",
            "synthetic-adjacent-150"
        ];
        for (uint256 k = 0; k < ns.length; ++k) {
            CometFixture.Fx memory f = CometFixture.load(ns[k]);
            uint256 n = h.verifyAll(CometFixture.sub(f));
            vm.snapshotGasLastCall("full-verification", string.concat("verifyAll_", ns[k]));
            assertEq(n, f.votes.length);
        }
    }
}

// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test, Vm } from "forge-std/Test.sol";
import { Ownable } from "@openzeppelin/contracts/access/Ownable.sol";
import { TendermintLightClient } from "../../src/TendermintLightClient.sol";
import { BondManager } from "../../src/BondManager.sol";
import { ITendermintLightClient as T } from "../../src/interfaces/ITendermintLightClient.sol";
import { CometHarness } from "../helpers/CometHarness.sol";
import { CometFixture } from "../helpers/CometFixture.sol";

/// @notice SPEC §6.2–§6.6 against real devnet headers and synthetic commits built with
/// CometBFT's own Go types (tools/fixturegen).
contract TendermintLightClientTest is Test {
    using CometFixture for CometFixture.Fx;

    uint64 internal constant TRUSTING = 20 minutes;
    uint64 internal constant DRIFT = 10;
    uint64 internal constant W = 60;
    uint256 internal constant MIN_BOND = 0.01 ether;
    address internal constant BURN = 0x000000000000000000000000000000000000dEaD;

    CometHarness internal harness = new CometHarness();
    address internal relayer = makeAddr("relayer");
    address internal relayer2 = makeAddr("relayer2");
    address internal watcher = makeAddr("watcher");
    address internal guardian = makeAddr("guardian");

    TendermintLightClient internal lc;
    BondManager internal bonds;

    string[12] internal all = [
        "devnet-adjacent",
        "devnet-skipping",
        "synthetic-adjacent-4",
        "synthetic-adjacent-10",
        "synthetic-adjacent-25",
        "synthetic-adjacent-50",
        "synthetic-adjacent-100",
        "synthetic-adjacent-150",
        "synthetic-skipping-valset-change",
        "synthetic-absent-nil-round1",
        "synthetic-forged-signature",
        "synthetic-zip215-only-signature"
    ];

    function _deploy(CometFixture.Fx memory f) internal {
        lc = new TendermintLightClient(
            f.chainId,
            TRUSTING,
            DRIFT,
            W,
            MIN_BOND,
            f.trustedHeight,
            f.trusted,
            address(this),
            guardian
        );
        bonds = lc.bonds();
        vm.warp(f.timeNs / 1e9 + 1);
        _fund(relayer);
        _fund(relayer2);
    }

    function _fund(address who) internal {
        vm.deal(who, 1 ether);
        vm.prank(who);
        bonds.deposit{ value: 1 ether }();
    }

    function _setup(string memory name)
        internal
        returns (CometFixture.Fx memory f, T.HeaderSubmission memory s)
    {
        f = CometFixture.load(name);
        s = f.sub();
        _deploy(f);
    }

    function _submit(CometFixture.Fx memory f, T.HeaderSubmission memory s, address who)
        internal
        returns (bytes32 id)
    {
        vm.prank(who);
        id = lc.submitHeader(f.trustedHeight, s);
    }

    // ── Encodings match CometBFT byte for byte
    // ─────────────────────────────

    function test_encodingsMatchCometBFT() public view {
        for (uint256 n = 0; n < all.length; ++n) {
            CometFixture.Fx memory f = CometFixture.load(all[n]);
            T.HeaderSubmission memory s = f.sub();
            assertEq(harness.headerHash(s.header), f.headerHash, all[n]);
            assertEq(harness.validatorSetHash(s.validators), s.header.validatorsHash, all[n]);
            for (uint256 i = 0; i < f.votes.length; ++i) {
                if (f.votes[i].flag != 2) continue;
                assertEq(harness.voteSignBytes(s, i), f.votes[i].sign_bytes, all[n]);
            }
        }
    }

    function test_merkleRootEdgeCases() public view {
        assertEq(harness.merkleRoot(new bytes32[](0)), sha256(""));
        bytes32[] memory one = new bytes32[](1);
        one[0] = keccak256("x");
        assertEq(harness.merkleRoot(one), one[0]);
        assertEq(harness.varint(300), hex"ac02");
        assertEq(harness.varint(0), hex"00");
    }

    // ── Honest headers: every signature survives a challenge, then finalizes ──

    function test_devnetAdjacentFinalizes() public {
        _honestFlow("devnet-adjacent");
    }

    function test_devnetSkippingFinalizes() public {
        _honestFlow("devnet-skipping");
    }

    function test_skippingWithValidatorSetChangeFinalizes() public {
        _honestFlow("synthetic-skipping-valset-change");
    }

    function test_absentNilAndRoundOneFinalizes() public {
        _honestFlow("synthetic-absent-nil-round1");
    }

    /// @dev A signature only ZIP-215 accepts must not let anyone slash an honest relayer.
    function test_zip215OnlySignatureCannotBeSlashed() public {
        _honestFlow("synthetic-zip215-only-signature");
    }

    function test_syntheticSetsFinalize() public {
        _honestFlow("synthetic-adjacent-4");
        _honestFlow("synthetic-adjacent-25");
        _honestFlow("synthetic-adjacent-150");
    }

    function _honestFlow(string memory name) internal {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup(name);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, f.height));
        lc.finalizedAppHash(f.height);

        bytes32 id = _submit(f, s, relayer);
        assertEq(bonds.accountOf(relayer).locked, MIN_BOND);

        for (uint256 i = 0; i < f.votes.length; ++i) {
            vm.prank(watcher);
            if (f.votes[i].flag == 2) {
                assertTrue(f.votes[i].valid, "honest fixture has an invalid signature");
                vm.expectRevert(abi.encodeWithSelector(T.SignatureValid.selector, i));
            } else {
                vm.expectRevert(abi.encodeWithSelector(T.NotCommitSignature.selector, i));
            }
            lc.challengeSignature(id, f.trustedHeight, s, i);
        }

        vm.expectRevert(T.ChallengeWindowOpen.selector);
        lc.finalize(id);
        vm.warp(block.timestamp + W);
        vm.expectEmit(address(lc));
        emit T.HeaderFinalized(id, f.height, f.appHash);
        lc.finalize(id);

        assertEq(lc.finalizedAppHash(f.height), f.appHash);
        assertEq(lc.latestHeight(), f.height);
        assertEq(lc.consensusState(f.height).timestampNs, f.timeNs);
        assertEq(bonds.accountOf(relayer).locked, 0);
        assertEq(lc.pendingHeader(id).submitter, address(0));
    }

    // ── Forged header: one invalid signature, caught by a challenge
    // ──────────

    function test_forgedSignatureIsSlashed() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 id = _submit(f, s, relayer);
        uint256 forged = type(uint256).max;
        for (uint256 i = 0; i < f.votes.length; ++i) {
            if (!f.votes[i].valid) forged = i;
        }
        assertEq(forged, 2);

        uint256 burnBefore = BURN.balance;
        vm.expectEmit(address(lc));
        emit T.HeaderRejected(id, forged, watcher);
        vm.prank(watcher);
        lc.challengeSignature(id, f.trustedHeight, s, forged);

        assertEq(bonds.accountOf(relayer).balance, 1 ether - MIN_BOND);
        assertEq(bonds.accountOf(relayer).locked, 0);
        assertEq(bonds.accountOf(watcher).balance, MIN_BOND / 2);
        assertEq(BURN.balance - burnBefore, MIN_BOND - MIN_BOND / 2);
        assertEq(bonds.totalBurned(), MIN_BOND - MIN_BOND / 2);
        assertEq(address(bonds).balance, bonds.totalBalance());

        vm.warp(block.timestamp + W);
        vm.expectRevert(abi.encodeWithSelector(T.UnknownPending.selector, id));
        lc.finalize(id);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, f.height));
        lc.finalizedAppHash(f.height);
    }

    function test_selfChallengeStillCostsHalfTheBond() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 id = _submit(f, s, relayer);
        vm.prank(relayer);
        lc.challengeSignature(id, f.trustedHeight, s, 2);
        assertEq(bonds.accountOf(relayer).balance, 1 ether - MIN_BOND + MIN_BOND / 2);
    }

    function test_unchallengedForgeryFinalizes() public {
        // Documents the 1-honest-watcher assumption (A-3): with no challenge, it finalizes.
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 id = _submit(f, s, relayer);
        vm.warp(block.timestamp + W);
        lc.finalize(id);
        assertEq(lc.finalizedAppHash(f.height), f.appHash);
    }

    // ── Every pending header can be challenged in an ordinary transaction
    // ──

    /// @dev The largest transaction nodes accept into their pool (go-ethereum's txMaxSize),
    /// and the most gas one may use (EIP-7825).
    uint256 internal constant POOL_TX_SIZE = 128 * 1024;
    uint256 internal constant TX_GAS_CAP = 1 << 24;

    /// @dev A forged header that names many validators. A contract can build it from a small
    /// transaction, but its challenge has to carry all of it.
    function test_rejectsAHeaderTooLargeToChallenge() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        uint256 k = s.validators.length;
        uint256 n = k + 600;
        T.HeaderSubmission memory big = f.sub();
        big.header.height = f.trustedHeight + 2;
        big.trustedValidators = s.validators;
        big.validators = new T.Validator[](n);
        big.commit.signatures = new T.CommitSig[](n);
        big.trustedIndex = new uint256[](n);
        for (uint256 i = 0; i < n; ++i) {
            if (i < k) {
                big.validators[i] = s.validators[i];
                big.commit.signatures[i] = s.commit.signatures[i];
                big.trustedIndex[i] = i;
            } else {
                big.commit.signatures[i].flag = 1;
            }
        }
        big.header.validatorsHash = harness.validatorSetHash(big.validators);
        big.commit.blockHash = harness.headerHash(big.header);
        _expectTooLarge(f.trustedHeight, big);
    }

    /// @dev An adjacent header does not use the trusted set or its index, so nothing else
    /// limits them.
    function test_rejectsAnAdjacentHeaderPaddedWithUnusedLists() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        s.trustedIndex = new uint256[](5000);
        _expectTooLarge(f.trustedHeight, s);
        s.trustedIndex = new uint256[](0);
        s.trustedValidators = new T.Validator[](2500);
        _expectTooLarge(f.trustedHeight, s);
    }

    function _expectTooLarge(uint64 trustedHeight, T.HeaderSubmission memory s) internal {
        uint256 size = abi.encode(trustedHeight, s).length;
        vm.expectRevert(abi.encodeWithSelector(T.SubmissionTooLarge.selector, size));
        vm.prank(relayer);
        lc.submitHeader(trustedHeight, s);
    }

    /// @dev The largest forged header the contract takes, with no zero byte to make it cheap,
    /// is still challenged by a transaction every node accepts.
    function test_largestSubmissionCanBeChallenged() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        uint256 room = lc.MAX_SUBMISSION_SIZE() - abi.encode(f.trustedHeight, s).length;
        s.trustedIndex = new uint256[](room / 32);
        for (uint256 i = 0; i < s.trustedIndex.length; ++i) {
            s.trustedIndex[i] = type(uint256).max;
        }
        assertGt(abi.encode(f.trustedHeight, s).length + 32, lc.MAX_SUBMISSION_SIZE());
        bytes32 id = _submit(f, s, relayer);

        bytes memory data = abi.encodeCall(lc.challengeSignature, (id, f.trustedHeight, s, 2));
        // A signed type-2 transaction adds less than 200 bytes to its data.
        assertLt(data.length + 200, POOL_TX_SIZE);
        uint256 nonZero = 0;
        for (uint256 i = 0; i < data.length; ++i) {
            if (data[i] != 0) ++nonZero;
        }
        uint256 tokens = data.length + 3 * nonZero;
        vm.prank(watcher);
        uint256 gas = gasleft();
        (bool ok,) = address(lc).call(data);
        gas -= gasleft();
        assertTrue(ok);
        assertEq(bonds.accountOf(watcher).balance, MIN_BOND / 2);
        assertLt(21_000 + 4 * tokens + gas, TX_GAS_CAP);
        assertLt(21_000 + 10 * tokens, TX_GAS_CAP); // EIP-7623 floor
    }

    // ── Challenge rejections
    // ──────────────────────────────────────────────

    function test_challengeRejections() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 id = _submit(f, s, relayer);

        vm.expectRevert(abi.encodeWithSelector(T.UnknownPending.selector, bytes32(0)));
        lc.challengeSignature(bytes32(0), f.trustedHeight, s, 2);

        vm.expectRevert(T.SubmissionMismatch.selector);
        lc.challengeSignature(id, f.trustedHeight + 1, s, 2);

        T.HeaderSubmission memory other = f.sub();
        other.commit.signatures[2].signature[0] ^= 0x01;
        vm.expectRevert(T.SubmissionMismatch.selector);
        lc.challengeSignature(id, f.trustedHeight, other, 2);

        vm.expectRevert(abi.encodeWithSelector(T.NotCommitSignature.selector, 9));
        lc.challengeSignature(id, f.trustedHeight, s, 9);

        vm.warp(block.timestamp + W);
        vm.expectRevert(T.ChallengeWindowClosed.selector);
        lc.challengeSignature(id, f.trustedHeight, s, 2);
    }

    // ── Submission rejections (SPEC §6.2 checks 1–9)
    // ──────────────────────

    function test_rejectsUnknownOrExpiredTrustedState() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, f.trustedHeight - 1));
        vm.prank(relayer);
        lc.submitHeader(f.trustedHeight - 1, s);

        vm.warp(f.trusted.timestampNs / 1e9 + TRUSTING);
        vm.expectRevert(abi.encodeWithSelector(T.TrustedStateExpired.selector, f.trustedHeight));
        _submit(f, s, relayer);
    }

    function test_rejectsBadHeaderBasics() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");

        T.HeaderSubmission memory bad = f.sub();
        bad.header.chainId = "other-chain";
        vm.expectRevert(T.ChainIdMismatch.selector);
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.header.timeNanos = 1e9;
        vm.expectRevert(T.InvalidParameter.selector);
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.header.timeSeconds = uint64(f.trusted.timestampNs / 1e9) - 1;
        vm.expectRevert(T.TimeNotIncreasing.selector);
        _submit(f, bad, relayer);

        vm.warp(f.timeNs / 1e9 - DRIFT);
        vm.expectRevert(T.HeaderFromFuture.selector);
        _submit(f, s, relayer);
    }

    function test_rejectsHeightNotAboveTrusted() public {
        CometFixture.Fx memory f = CometFixture.load("devnet-adjacent");
        T.HeaderSubmission memory s = f.sub();
        f.trustedHeight = f.height;
        _deploy(f);
        vm.expectRevert(T.HeightNotIncreasing.selector);
        _submit(f, s, relayer);
    }

    function test_rejectsAlreadyFinalizedHeight() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        bytes32 id = _submit(f, s, relayer);
        vm.warp(block.timestamp + W);
        lc.finalize(id);
        vm.expectRevert(abi.encodeWithSelector(T.AlreadyFinalized.selector, f.height));
        _submit(f, s, relayer);
    }

    function test_rejectsHashAndValidatorMismatches() public {
        (CometFixture.Fx memory f,) = _setup("devnet-adjacent");

        T.HeaderSubmission memory bad = f.sub();
        bad.header.appHash = keccak256("forged state");
        vm.expectRevert(
            abi.encodeWithSelector(
                T.HeaderHashMismatch.selector, harness.headerHash(bad.header), f.headerHash
            )
        );
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.validators[0].power += 1;
        vm.expectRevert(T.ValidatorSetMismatch.selector);
        _submit(f, bad, relayer);

        bad = f.sub();
        T.CommitSig[] memory fewer = new T.CommitSig[](bad.commit.signatures.length - 1);
        for (uint256 i = 0; i < fewer.length; ++i) {
            fewer[i] = bad.commit.signatures[i];
        }
        bad.commit.signatures = fewer;
        vm.expectRevert(T.SignatureCountMismatch.selector);
        _submit(f, bad, relayer);
    }

    function test_rejectsAdjacentHeaderWithUnexpectedValidators() public {
        CometFixture.Fx memory f = CometFixture.load("devnet-adjacent");
        T.HeaderSubmission memory s = f.sub();
        f.trusted.nextValidatorsHash = keccak256("other set");
        _deploy(f);
        vm.expectRevert(T.ValidatorSetMismatch.selector);
        _submit(f, s, relayer);
    }

    function test_rejectsBadTrustEvidence() public {
        (CometFixture.Fx memory f,) = _setup("synthetic-skipping-valset-change");

        T.HeaderSubmission memory bad = f.sub();
        bad.trustedValidators[0].power += 1;
        vm.expectRevert(T.TrustedValidatorSetMismatch.selector);
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.trustedIndex = new uint256[](1);
        vm.expectRevert(abi.encodeWithSelector(T.TrustedIndexInvalid.selector, 10));
        _submit(f, bad, relayer);

        // Counting one trusted validator twice.
        bad = f.sub();
        (uint256 a, uint256 b) = _twoMatched(bad);
        bad.trustedIndex[b] = bad.trustedIndex[a];
        vm.expectRevert(abi.encodeWithSelector(T.TrustedIndexInvalid.selector, b));
        _submit(f, bad, relayer);

        // An index whose key differs from the signer's.
        bad = f.sub();
        (a, b) = _twoMatched(bad);
        (bad.trustedIndex[a], bad.trustedIndex[b]) = (bad.trustedIndex[b], bad.trustedIndex[a]);
        vm.expectRevert(abi.encodeWithSelector(T.TrustedIndexInvalid.selector, a));
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.trustedIndex[a] = bad.trustedValidators.length;
        vm.expectRevert(abi.encodeWithSelector(T.TrustedIndexInvalid.selector, a));
        _submit(f, bad, relayer);

        // No overlap claimed: 0 ≤ 1/3 of the trusted set.
        bad = f.sub();
        for (uint256 i = 0; i < bad.trustedIndex.length; ++i) {
            bad.trustedIndex[i] = type(uint256).max;
        }
        vm.expectRevert(T.InsufficientTrust.selector);
        _submit(f, bad, relayer);
    }

    function _twoMatched(T.HeaderSubmission memory s) internal pure returns (uint256 a, uint256 b) {
        a = type(uint256).max;
        for (uint256 i = 0; i < s.trustedIndex.length; ++i) {
            if (s.trustedIndex[i] == type(uint256).max) continue;
            if (a == type(uint256).max) a = i;
            else return (a, i);
        }
        revert("fixture has fewer than two trusted signers");
    }

    function test_rejectsBadFlagsAndQuorum() public {
        (CometFixture.Fx memory f,) = _setup("devnet-adjacent");

        T.HeaderSubmission memory bad = f.sub();
        bad.commit.signatures[1].flag = 4;
        vm.expectRevert(abi.encodeWithSelector(T.InvalidFlag.selector, 1));
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.commit.signatures[1].flag = 1;
        vm.expectRevert(abi.encodeWithSelector(T.InvalidSignatureLength.selector, 1));
        _submit(f, bad, relayer);

        bad = f.sub();
        bad.commit.signatures[1].signature = new bytes(63);
        vm.expectRevert(abi.encodeWithSelector(T.InvalidSignatureLength.selector, 1));
        _submit(f, bad, relayer);

        // Two of four equal-power validators absent: 2/4 ≤ 2/3.
        bad = f.sub();
        for (uint256 i = 0; i < 2; ++i) {
            bad.commit.signatures[i].flag = 1;
            bad.commit.signatures[i].signature = "";
        }
        vm.expectRevert(T.InsufficientQuorum.selector);
        _submit(f, bad, relayer);

        // Nil votes do not count toward the quorum either.
        bad = f.sub();
        bad.commit.signatures[0].flag = 3;
        bad.commit.signatures[1].flag = 3;
        vm.expectRevert(T.InsufficientQuorum.selector);
        _submit(f, bad, relayer);
    }

    function test_rejectsWithoutBond() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        address nobody = makeAddr("nobody");
        vm.expectRevert(
            abi.encodeWithSelector(BondManager.InsufficientAvailable.selector, 0, MIN_BOND)
        );
        _submit(f, s, nobody);
    }

    function test_rejectsDuplicatePendingInOneBlock() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        bytes32 id = _submit(f, s, relayer);
        vm.expectRevert(abi.encodeWithSelector(T.DuplicatePending.selector, id));
        _submit(f, s, relayer);
        vm.roll(block.number + 1);
        _submit(f, s, relayer);
        assertEq(bonds.accountOf(relayer).locked, 2 * MIN_BOND);
    }

    // ── Finalization, misbehaviour and recovery
    // ───────────────────────────

    function test_identicalHeadersFromTwoRelayersBothFinalize() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        bytes32 id1 = _submit(f, s, relayer);
        bytes32 id2 = _submit(f, s, relayer2);
        vm.warp(block.timestamp + W);
        lc.finalize(id1);
        vm.expectEmit(address(lc));
        emit T.HeaderFinalized(id2, f.height, f.appHash);
        lc.finalize(id2);
        assertFalse(lc.frozen());
        assertEq(bonds.accountOf(relayer2).locked, 0);
    }

    function test_conflictingHeadersFreezeAndOwnerRecovers() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        T.HeaderSubmission memory fork = f.sub();
        fork.header.appHash = keccak256("conflicting state");
        fork.commit.blockHash = harness.headerHash(fork.header);

        bytes32 honest = _submit(f, s, relayer);
        bytes32 conflicting = _submit(f, fork, relayer2);
        vm.warp(block.timestamp + W);
        lc.finalize(honest);
        vm.expectEmit(address(lc));
        emit T.Misbehaviour(conflicting, f.height);
        lc.finalize(conflicting);

        assertTrue(lc.frozen());
        assertEq(bonds.accountOf(relayer2).locked, 0);
        vm.expectRevert(T.ClientFrozen.selector);
        lc.finalizedAppHash(f.height);
        vm.expectRevert(T.ClientFrozen.selector);
        _submit(f, s, relayer);

        T.ConsensusState memory cs = lc.consensusState(f.height);
        vm.prank(relayer);
        vm.expectRevert(
            abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, relayer)
        );
        lc.recover(f.height, cs);
        vm.expectRevert(T.InvalidParameter.selector);
        lc.recover(0, cs);
        lc.recover(f.height, cs);
        assertFalse(lc.frozen());
        assertEq(lc.finalizedAppHash(f.height), f.appHash);
    }

    function test_pendingHeaderIsDiscardedWhileFrozen() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        T.HeaderSubmission memory fork = f.sub();
        fork.header.appHash = keccak256("conflicting state");
        fork.commit.blockHash = harness.headerHash(fork.header);
        bytes32 a = _submit(f, s, relayer);
        bytes32 b = _submit(f, fork, relayer2);
        vm.roll(block.number + 1);
        bytes32 c = _submit(f, s, relayer);
        vm.warp(block.timestamp + W);
        lc.finalize(a);
        lc.finalize(b);
        vm.expectEmit(address(lc));
        emit T.HeaderDiscarded(c);
        lc.finalize(c);
        assertEq(bonds.accountOf(relayer).locked, 0);
    }

    function test_recoverOnlyWhenFrozenOrExpired() public {
        (CometFixture.Fx memory f,) = _setup("devnet-adjacent");
        vm.expectRevert(T.RecoveryNotNeeded.selector);
        lc.recover(f.height, f.trusted);
        T.ConsensusState memory zero;
        vm.expectRevert(T.InvalidParameter.selector);
        lc.recover(f.height, zero);

        vm.warp(f.trusted.timestampNs / 1e9 + TRUSTING);
        vm.expectEmit(address(lc));
        emit T.Recovered(f.height + 1000, f.trusted.appHash);
        lc.recover(f.height + 1000, f.trusted);
        assertEq(lc.latestHeight(), f.height + 1000);
    }

    function test_guardianOrOwnerFreezes() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        vm.prank(relayer);
        vm.expectRevert(T.NotGuardianOrOwner.selector);
        lc.freeze();

        vm.expectEmit(address(lc));
        emit T.Frozen(guardian);
        vm.prank(guardian);
        lc.freeze();
        assertTrue(lc.frozen());
        vm.expectRevert(T.ClientFrozen.selector);
        lc.finalizedAppHash(f.trustedHeight);
        vm.expectRevert(T.ClientFrozen.selector);
        _submit(f, s, relayer);
        vm.prank(guardian);
        vm.expectRevert(T.ClientFrozen.selector);
        lc.freeze();

        // The guardian can stop the client, never choose what it trusts.
        vm.prank(guardian);
        vm.expectRevert(
            abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, guardian)
        );
        lc.recover(f.trustedHeight, f.trusted);
        lc.recover(f.trustedHeight, f.trusted);
        lc.freeze(); // the owner
        assertTrue(lc.frozen());
    }

    function test_setGuardian() public {
        _setup("devnet-adjacent");
        assertEq(lc.guardian(), guardian);
        vm.prank(guardian);
        vm.expectRevert(
            abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, guardian)
        );
        lc.setGuardian(relayer);
        vm.expectRevert(T.InvalidParameter.selector);
        lc.setGuardian(address(0));
        vm.expectEmit(address(lc));
        emit T.GuardianSet(relayer2);
        lc.setGuardian(relayer2);
        vm.prank(guardian);
        vm.expectRevert(T.NotGuardianOrOwner.selector);
        lc.freeze();
        vm.prank(relayer2);
        lc.freeze();
    }

    /// @dev A header still pending at recovery is discarded even when its window closes after
    /// it, and the same header can then be submitted against the recovered state.
    function test_recoveryDiscardsPendingHeaders() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        bytes32 id = _submit(f, s, relayer);
        assertEq(lc.pendingHeader(id).epoch, 0);
        vm.prank(guardian);
        lc.freeze();
        lc.recover(f.trustedHeight, f.trusted);
        assertEq(lc.epoch(), 1);

        vm.warp(block.timestamp + W);
        vm.expectEmit(address(lc));
        emit T.HeaderDiscarded(id);
        lc.finalize(id);
        assertEq(bonds.accountOf(relayer).locked, 0);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, f.height));
        lc.finalizedAppHash(f.height);

        id = _submit(f, s, relayer);
        vm.warp(block.timestamp + W);
        lc.finalize(id);
        assertEq(lc.finalizedAppHash(f.height), f.appHash);
    }

    /// @dev Freezing and recovering do not save a forger's bond inside the window.
    function test_forgedHeaderIsSlashedAfterRecovery() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 id = _submit(f, s, relayer);
        lc.freeze();
        lc.recover(f.trustedHeight, f.trusted);
        vm.prank(watcher);
        lc.challengeSignature(id, f.trustedHeight, s, 2);
        assertEq(bonds.accountOf(relayer).balance, 1 ether - MIN_BOND);
    }

    // ── A missed forgery (assumption A-3 broken) is contained by freeze and recover
    // ─

    /// @dev If every watcher misses one window, a forged header can name the forger's own key
    /// as the next validator set. The headers after it carry valid signatures and can sit at
    /// heights the source chain has not reached, so no challenge or conflict stops them.
    function test_missedForgeryIsFrozenAndRecovered() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory real) = _setup("devnet-adjacent");
        (bytes32 pub, bytes32 key) = vm.createEd25519Key(bytes32(uint256(1)));
        T.Validator[] memory own = new T.Validator[](1);
        own[0] = T.Validator({ pubKey: pub, power: 100 });

        T.HeaderSubmission memory forged = f.sub();
        forged.header.appHash = keccak256("forged");
        forged.header.nextValidatorsHash = harness.validatorSetHash(own);
        forged.commit.blockHash = harness.headerHash(forged.header);
        bytes32 id = _submit(f, forged, relayer2);
        vm.warp(block.timestamp + W);
        lc.finalize(id);

        uint64 far = f.height + 1_000_000;
        T.HeaderSubmission memory next = _signedBy(f, own, key, far);
        vm.prank(relayer2);
        id = lc.submitHeader(f.height, next);
        vm.expectRevert(abi.encodeWithSelector(T.SignatureValid.selector, 0));
        lc.challengeSignature(id, f.height, next, 0);
        vm.warp(block.timestamp + W);
        lc.finalize(id);
        assertEq(lc.latestHeight(), far);
        vm.expectRevert(abi.encodeWithSelector(T.AlreadyFinalized.selector, f.height));
        _submit(f, real, relayer);

        // One more forged header is pending when the guardian acts.
        T.HeaderSubmission memory last = _signedBy(f, own, key, far + 1);
        vm.prank(relayer2);
        id = lc.submitHeader(far, last);
        vm.prank(guardian);
        lc.freeze();
        lc.recover(f.trustedHeight, f.trusted);

        assertEq(lc.latestHeight(), f.trustedHeight);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, f.height));
        lc.finalizedAppHash(f.height);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, far));
        lc.finalizedAppHash(far);
        // Neither the forged states nor the forged validator set can be built on again.
        vm.prank(relayer2);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, far));
        lc.submitHeader(far, last);
        vm.warp(block.timestamp + W);
        lc.finalize(id);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, far + 1));
        lc.finalizedAppHash(far + 1);

        // The real chain continues from the recovered state.
        id = _submit(f, real, relayer);
        vm.warp(block.timestamp + W);
        lc.finalize(id);
        assertEq(lc.finalizedAppHash(f.height), f.appHash);
        assertEq(lc.latestHeight(), f.height);
    }

    function _signedBy(
        CometFixture.Fx memory f,
        T.Validator[] memory own,
        bytes32 key,
        uint64 height
    ) internal view returns (T.HeaderSubmission memory s) {
        s = f.sub();
        s.header.height = height;
        s.header.timeSeconds = uint64(block.timestamp);
        s.header.appHash = keccak256(abi.encode("forged", height));
        s.header.validatorsHash = harness.validatorSetHash(own);
        s.header.nextValidatorsHash = s.header.validatorsHash;
        s.validators = own;
        s.trustedValidators = own;
        s.trustedIndex = new uint256[](1);
        T.CommitSig[] memory sigs = new T.CommitSig[](1);
        sigs[0] = s.commit.signatures[0];
        sigs[0].flag = 2;
        s.commit.signatures = sigs;
        s.commit.blockHash = harness.headerHash(s.header);
        sigs[0].signature = vm.signEd25519("", harness.voteSignBytes(s, 0), key);
    }

    function test_finalizeUnknown() public {
        _setup("devnet-adjacent");
        vm.expectRevert(abi.encodeWithSelector(T.UnknownPending.selector, bytes32(uint256(1))));
        lc.finalize(bytes32(uint256(1)));
    }

    function test_constructorRejectsBadParameters() public {
        CometFixture.Fx memory f = CometFixture.load("devnet-adjacent");
        vm.expectRevert(T.InvalidParameter.selector);
        new TendermintLightClient(
            "", TRUSTING, DRIFT, W, MIN_BOND, 1, f.trusted, address(this), guardian
        );
        vm.expectRevert(T.InvalidParameter.selector);
        new TendermintLightClient(
            f.chainId, W, DRIFT, W, MIN_BOND, 1, f.trusted, address(this), guardian
        );
        vm.expectRevert(T.InvalidParameter.selector);
        new TendermintLightClient(
            f.chainId, TRUSTING, DRIFT, 0, MIN_BOND, 1, f.trusted, address(this), guardian
        );
        vm.expectRevert(T.InvalidParameter.selector);
        new TendermintLightClient(
            f.chainId, TRUSTING, DRIFT, W, MIN_BOND, 0, f.trusted, address(this), guardian
        );
        vm.expectRevert(T.InvalidParameter.selector);
        new TendermintLightClient(
            f.chainId, TRUSTING, DRIFT, W, MIN_BOND, 1, f.trusted, address(this), address(0)
        );
        T.ConsensusState memory zero;
        vm.expectRevert(T.InvalidParameter.selector);
        new TendermintLightClient(
            f.chainId, TRUSTING, DRIFT, W, MIN_BOND, 1, zero, address(this), guardian
        );
        vm.expectRevert(BondManager.InvalidParameter.selector);
        new TendermintLightClient(
            f.chainId, TRUSTING, DRIFT, W, 1, 1, f.trusted, address(this), guardian
        );
    }

    function test_withdrawalDelayIsMaxOfTwoWindowsAndOneHour() public {
        CometFixture.Fx memory f = CometFixture.load("devnet-adjacent");
        TendermintLightClient a = new TendermintLightClient(
            f.chainId, 3 hours, DRIFT, W, MIN_BOND, 1, f.trusted, address(this), guardian
        );
        assertEq(a.bonds().withdrawalDelay(), 1 hours);
        TendermintLightClient b = new TendermintLightClient(
            f.chainId, 3 hours, DRIFT, 1 hours, MIN_BOND, 1, f.trusted, address(this), guardian
        );
        assertEq(b.bonds().withdrawalDelay(), 2 hours);
    }

    // ── Gas (reported in BENCHMARKS via forge snapshots)
    // ───────────────────

    function test_gasByValidatorCount() public {
        string[8] memory ns = [
            "synthetic-adjacent-4",
            "synthetic-adjacent-10",
            "synthetic-adjacent-25",
            "synthetic-adjacent-31",
            "synthetic-adjacent-32",
            "synthetic-adjacent-50",
            "synthetic-adjacent-100",
            "synthetic-adjacent-150"
        ];
        for (uint256 k = 0; k < ns.length; ++k) {
            (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup(ns[k]);
            // snapshotGasLastCall records the call as a transaction: base, calldata and
            // execution gas (checked against anvil receipts, test/bench/GasMethod.t.sol).
            vm.prank(relayer);
            bytes32 id = lc.submitHeader(f.trustedHeight, s);
            vm.snapshotGasLastCall("tendermint-light-client", string.concat("submitHeader_", ns[k]));
            // The worst case a watcher pays: disputing a signature that turns out valid. The
            // challenge must fit in one transaction at every N for the fraud proof to work.
            vm.prank(watcher);
            (bool ok,) =
                address(lc).call(abi.encodeCall(lc.challengeSignature, (id, f.trustedHeight, s, 0)));
            assertFalse(ok, "valid signature challenged");
            vm.snapshotGasLastCall(
                "tendermint-light-client", string.concat("challengeSignature_valid_", ns[k])
            );
            vm.warp(block.timestamp + W);
            lc.finalize(id);
            vm.snapshotGasLastCall("tendermint-light-client", string.concat("finalize_", ns[k]));
        }
    }

    function test_gasSuccessfulChallenge() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 id = _submit(f, s, relayer);
        vm.prank(watcher);
        lc.challengeSignature(id, f.trustedHeight, s, 2);
        vm.snapshotGasLastCall("tendermint-light-client", "challengeSignature_success_4");
    }

    // ── Data availability of submissions (docs/security-review.md, TLC-DA-1)
    // ──────

    /// A submitter that calls submitHeader from a contract, decoding the submission from
    /// masked input, leaves no readable submission in the transaction's calldata. The
    /// watcher must still be able to rebuild it, from the logs alone, and slash.
    function test_watcherRecoversAHiddenSubmissionFromLogs() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) =
            _setup("synthetic-forged-signature");
        bytes32 mask = keccak256("mask");
        bytes memory masked = _xor(abi.encode(f.trustedHeight, s), mask);
        HiddenSubmitter hidden = new HiddenSubmitter(lc);
        vm.deal(address(hidden), 1 ether);
        hidden.bond{ value: 1 ether }(bonds);

        vm.recordLogs();
        bytes32 id = hidden.submit(masked, mask);
        (uint64 trustedHeight, T.HeaderSubmission memory recovered) = _publishedSubmission(id);

        assertEq(
            keccak256(abi.encode(trustedHeight, recovered)),
            keccak256(abi.encode(f.trustedHeight, s))
        );
        vm.prank(watcher);
        lc.challengeSignature(id, trustedHeight, recovered, 2);
        assertEq(bonds.accountOf(address(hidden)).balance, 1 ether - MIN_BOND);
        assertEq(bonds.accountOf(watcher).balance, MIN_BOND / 2);
    }

    function test_publishedSubmissionMatchesTheStoredHash() public {
        (CometFixture.Fx memory f, T.HeaderSubmission memory s) = _setup("devnet-adjacent");
        vm.recordLogs();
        bytes32 id = _submit(f, s, relayer);
        Vm.Log[] memory logs = vm.getRecordedLogs();
        bytes memory published;
        for (uint256 i = 0; i < logs.length; ++i) {
            if (logs[i].topics[0] == SUBMISSION_PUBLISHED) {
                assertEq(logs[i].topics[1], id);
                published = abi.decode(logs[i].data, (bytes));
            }
        }
        assertEq(keccak256(published), lc.pendingHeader(id).submissionHash);
        assertEq(published, abi.encode(f.trustedHeight, s));
    }

    bytes32 internal constant SUBMISSION_PUBLISHED =
        keccak256("SubmissionPublished(bytes32,bytes)");

    function _publishedSubmission(bytes32 id)
        internal
        returns (uint64 trustedHeight, T.HeaderSubmission memory sub)
    {
        Vm.Log[] memory logs = vm.getRecordedLogs();
        for (uint256 i = 0; i < logs.length; ++i) {
            if (
                logs[i].emitter == address(lc) && logs[i].topics[0] == SUBMISSION_PUBLISHED
                    && logs[i].topics[1] == id
            ) {
                bytes memory data = abi.decode(logs[i].data, (bytes));
                return abi.decode(data, (uint64, T.HeaderSubmission));
            }
        }
        revert("submission not published");
    }

    function _xor(bytes memory data, bytes32 mask) internal pure returns (bytes memory out) {
        out = new bytes(data.length);
        for (uint256 i = 0; i < data.length; ++i) {
            out[i] = data[i] ^ mask[i % 32];
        }
    }
}

/// @dev A bonded contract that decodes a masked submission and calls submitHeader
/// internally, so the submission never appears in calldata.
contract HiddenSubmitter {
    TendermintLightClient internal immutable lc;

    constructor(TendermintLightClient lc_) {
        lc = lc_;
    }

    function bond(BondManager bonds) external payable {
        bonds.deposit{ value: msg.value }();
    }

    function submit(bytes calldata masked, bytes32 mask) external returns (bytes32) {
        bytes memory data = new bytes(masked.length);
        for (uint256 i = 0; i < masked.length; ++i) {
            data[i] = masked[i] ^ mask[i % 32];
        }
        (uint64 trustedHeight, T.HeaderSubmission memory sub) =
            abi.decode(data, (uint64, T.HeaderSubmission));
        return this.forward(trustedHeight, sub);
    }

    /// @dev submitHeader takes calldata; an external self-call converts memory to calldata.
    function forward(uint64 trustedHeight, T.HeaderSubmission calldata sub)
        external
        returns (bytes32)
    {
        require(msg.sender == address(this), "self only");
        return lc.submitHeader(trustedHeight, sub);
    }
}

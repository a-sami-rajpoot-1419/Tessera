// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Ownable, Ownable2Step } from "@openzeppelin/contracts/access/Ownable2Step.sol";
import { BondManager } from "./BondManager.sol";
import { ILightClient } from "./interfaces/ILightClient.sol";
import { ITendermintLightClient } from "./interfaces/ITendermintLightClient.sol";
import { CometEncoding } from "./libraries/CometEncoding.sol";
import { Ed25519 } from "./libraries/Ed25519.sol";

/// @title TendermintLightClient
/// @notice Optimistic light client of a CometBFT chain (SPEC §6). A bonded relayer submits a
/// header; everything except the Ed25519 signatures is checked at once. During the challenge
/// window anyone may force on-chain verification of one signature: an invalid one rejects the
/// header and slashes the submitter. Unchallenged headers finalize after the window.
contract TendermintLightClient is ILightClient, ITendermintLightClient, Ownable2Step {
    uint8 internal constant FLAG_ABSENT = 1;
    uint8 internal constant FLAG_COMMIT = 2;
    uint8 internal constant FLAG_NIL = 3;
    uint256 internal constant NO_INDEX = type(uint256).max;
    /// @notice Largest `abi.encode(trustedHeight, sub)` accepted. A challenge carries the whole
    /// submission, and nodes refuse transactions above 128 KiB, so a larger header could not be
    /// challenged. The rest of the 128 KiB is room for the challenge's own fields.
    uint256 public constant MAX_SUBMISSION_SIZE = 120_000;

    bytes32 public immutable chainIdHash;
    uint64 public immutable trustingPeriod;
    uint64 public immutable maxClockDrift;
    uint64 public immutable challengeWindow;
    BondManager public immutable bonds;

    uint64 public latestHeight;
    /// @notice May freeze the client, as the owner may; only the owner recovers it.
    address public guardian;
    /// @notice Counts recoveries. States and pending headers belong to the epoch they were
    /// created in, and a recovery starts a new one, so nothing accepted before it is used again.
    uint64 public epoch;
    bool public frozen;

    mapping(uint64 epoch => mapping(uint64 height => ConsensusState)) private _states;
    mapping(bytes32 pendingId => PendingHeader) private _pending;

    /// @param chainId The source chain ID, e.g. "pion-1".
    /// @param trustedHeight Height of the checkpoint; its source is recorded with the deployment.
    constructor(
        bytes memory chainId,
        uint64 trustingPeriod_,
        uint64 maxClockDrift_,
        uint64 challengeWindow_,
        uint256 minBond,
        uint64 trustedHeight,
        ConsensusState memory trusted,
        address owner_,
        address guardian_
    ) Ownable(owner_) {
        if (
            chainId.length == 0 || trustingPeriod_ <= challengeWindow_ || challengeWindow_ == 0
                || trustedHeight == 0 || trusted.timestampNs == 0 || guardian_ == address(0)
        ) revert InvalidParameter();
        chainIdHash = keccak256(chainId);
        trustingPeriod = trustingPeriod_;
        maxClockDrift = maxClockDrift_;
        challengeWindow = challengeWindow_;
        // Withdrawals wait max(2W, 1 h) (SPEC §9).
        uint64 delay = 2 * challengeWindow_ > 1 hours ? 2 * challengeWindow_ : 1 hours;
        bonds = new BondManager(minBond, delay);
        guardian = guardian_;
        emit GuardianSet(guardian_);
        _states[0][trustedHeight] = trusted;
        latestHeight = trustedHeight;
        emit Recovered(trustedHeight, trusted.appHash);
    }

    // ── ILightClient
    // ────────────────────────────────────────────────────────

    /// @inheritdoc ILightClient
    function finalizedAppHash(uint64 height) external view returns (bytes32) {
        if (frozen) revert ClientFrozen();
        ConsensusState storage s = _states[epoch][height];
        if (s.timestampNs == 0) revert NotFinalized(height);
        return s.appHash;
    }

    // ── Submission
    // ──────────────────────────────────────────────────────────

    /// @notice Submits a header for optimistic acceptance (SPEC §6.2). Locks `minBond` of the
    /// caller's bond until the header is finalized or rejected.
    // slither-disable-next-line timestamp
    function submitHeader(uint64 trustedHeight, HeaderSubmission calldata sub)
        external
        returns (bytes32 pendingId)
    {
        if (frozen) revert ClientFrozen();
        ConsensusState memory trusted = _trustedState(trustedHeight);
        Header calldata h = sub.header;
        uint64 timeNs = _checkHeaderBasics(trustedHeight, trusted, h);

        bytes32 headerHash = CometEncoding.headerHash(h);
        if (headerHash != sub.commit.blockHash) {
            revert HeaderHashMismatch(headerHash, sub.commit.blockHash);
        }
        if (CometEncoding.validatorSetHash(sub.validators) != h.validatorsHash) {
            revert ValidatorSetMismatch();
        }
        if (sub.commit.signatures.length != sub.validators.length) revert SignatureCountMismatch();

        if (h.height == trustedHeight + 1) {
            if (h.validatorsHash != trusted.nextValidatorsHash) revert ValidatorSetMismatch();
        } else {
            _checkTrust(sub, trusted.nextValidatorsHash);
        }
        _checkQuorum(sub);

        pendingId = keccak256(abi.encode(h.height, headerHash, msg.sender, block.number));
        if (_pending[pendingId].submitter != address(0)) revert DuplicatePending(pendingId);
        uint64 deadline = uint64(block.timestamp) + challengeWindow;
        bytes memory submission = abi.encode(trustedHeight, sub);
        if (submission.length > MAX_SUBMISSION_SIZE) revert SubmissionTooLarge(submission.length);
        _pending[pendingId] = PendingHeader({
            submissionHash: keccak256(submission),
            submitter: msg.sender,
            height: h.height,
            deadline: deadline,
            epoch: epoch,
            state: ConsensusState({
                appHash: h.appHash,
                validatorsHash: h.validatorsHash,
                nextValidatorsHash: h.nextValidatorsHash,
                timestampNs: timeNs
            })
        });
        emit HeaderSubmitted(
            pendingId, h.height, msg.sender, trustedHeight, headerHash, h.appHash, deadline
        );
        emit SubmissionPublished(pendingId, submission);
        bonds.lock(msg.sender);
    }

    // ── Challenge
    // ───────────────────────────────────────────────────────────

    /// @notice Verifies signature `index` of a pending header on-chain (SPEC §6.4). If it is
    /// invalid the header is rejected and its submitter slashed; if valid, this reverts.
    function challengeSignature(
        bytes32 pendingId,
        uint64 trustedHeight,
        HeaderSubmission calldata sub,
        uint256 index
    ) external {
        PendingHeader storage p = _pending[pendingId];
        address submitter = p.submitter;
        if (submitter == address(0)) revert UnknownPending(pendingId);
        // slither-disable-next-line timestamp
        if (block.timestamp >= p.deadline) revert ChallengeWindowClosed();
        if (keccak256(abi.encode(trustedHeight, sub)) != p.submissionHash) {
            revert SubmissionMismatch();
        }
        if (index >= sub.commit.signatures.length) revert NotCommitSignature(index);
        CommitSig calldata cs = sub.commit.signatures[index];
        if (cs.flag != FLAG_COMMIT) revert NotCommitSignature(index);

        bytes memory signBytes = CometEncoding.voteSignBytes(sub, index);
        if (Ed25519.verify(sub.validators[index].pubKey, cs.signature, signBytes)) {
            revert SignatureValid(index);
        }
        delete _pending[pendingId];
        emit HeaderRejected(pendingId, index, msg.sender);
        bonds.slash(submitter, msg.sender);
    }

    // ── Finalization
    // ────────────────────────────────────────────────────────

    /// @notice Finalizes an unchallenged header once its window has passed (SPEC §6.6). A
    /// different state already finalized at the same height freezes the client. While frozen,
    /// or when a recovery came after the submission, the header is discarded.
    function finalize(bytes32 pendingId) external {
        PendingHeader memory p = _pending[pendingId];
        if (p.submitter == address(0)) revert UnknownPending(pendingId);
        // slither-disable-next-line timestamp
        if (block.timestamp < p.deadline) revert ChallengeWindowOpen();
        delete _pending[pendingId];

        if (frozen || p.epoch != epoch) {
            emit HeaderDiscarded(pendingId);
        } else {
            ConsensusState storage existing = _states[epoch][p.height];
            if (existing.timestampNs == 0) {
                _states[epoch][p.height] = p.state;
                if (p.height > latestHeight) latestHeight = p.height;
                emit HeaderFinalized(pendingId, p.height, p.state.appHash);
            } else if (keccak256(abi.encode(existing)) != keccak256(abi.encode(p.state))) {
                frozen = true;
                emit Misbehaviour(pendingId, p.height);
            } else {
                emit HeaderFinalized(pendingId, p.height, p.state.appHash);
            }
        }
        bonds.unlock(p.submitter);
    }

    // ── Freeze and recovery
    // ─────────────────────────────────────────────────

    /// @notice Stops submissions and executions at once (SPEC §10), for a finalized state that
    /// does not match the source chain. The guardian or the owner can freeze; only the owner
    /// recovers.
    function freeze() external {
        if (msg.sender != guardian && msg.sender != owner()) revert NotGuardianOrOwner();
        if (frozen) revert ClientFrozen();
        frozen = true;
        emit Frozen(msg.sender);
    }

    function setGuardian(address guardian_) external onlyOwner {
        if (guardian_ == address(0)) revert InvalidParameter();
        guardian = guardian_;
        emit GuardianSet(guardian_);
    }

    /// @notice Restarts the client from one trusted state when it is frozen or its latest state
    /// has expired (SPEC §10). Every earlier state and pending header is dropped: a forged state
    /// can vouch for others at any height, so none finalized before is kept. This is a trusted
    /// owner action.
    // slither-disable-next-line timestamp
    function recover(uint64 height, ConsensusState calldata state) external onlyOwner {
        if (height == 0 || state.timestampNs == 0) revert InvalidParameter();
        if (!frozen && !_expired(_states[epoch][latestHeight].timestampNs)) {
            revert RecoveryNotNeeded();
        }
        ++epoch;
        _states[epoch][height] = state;
        latestHeight = height;
        frozen = false;
        emit Recovered(height, state.appHash);
    }

    // ── Views
    // ───────────────────────────────────────────────────────────────

    function consensusState(uint64 height) external view returns (ConsensusState memory) {
        return _states[epoch][height];
    }

    function pendingHeader(bytes32 pendingId) external view returns (PendingHeader memory) {
        return _pending[pendingId];
    }

    // ── Internal checks
    // ─────────────────────────────────────────────────────

    // A zero timestamp is the "no state" sentinel; trusting-period expiry is time-based by
    // design (SPEC §6.1). Validators can skew block.timestamp by seconds, not by the 20-minute
    // trusting period.
    // slither-disable-next-line incorrect-equality,timestamp
    function _trustedState(uint64 trustedHeight) private view returns (ConsensusState memory s) {
        s = _states[epoch][trustedHeight];
        if (s.timestampNs == 0) revert NotFinalized(trustedHeight);
        if (_expired(s.timestampNs)) revert TrustedStateExpired(trustedHeight);
    }

    function _expired(uint64 timestampNs) private view returns (bool) {
        // slither-disable-next-line timestamp
        return timestampNs / 1e9 + trustingPeriod <= block.timestamp;
    }

    /// @dev Checks 2 and 3 of SPEC §6.2. Returns the header time in nanoseconds.
    function _checkHeaderBasics(
        uint64 trustedHeight,
        ConsensusState memory trusted,
        Header calldata h
    ) private view returns (uint64 timeNs) {
        if (keccak256(h.chainId) != chainIdHash) {
            revert ChainIdMismatch();
        }
        if (h.height <= trustedHeight) revert HeightNotIncreasing();
        if (h.timeNanos >= 1e9) revert InvalidParameter();
        timeNs = h.timeSeconds * 1e9 + h.timeNanos;
        if (timeNs <= trusted.timestampNs) revert TimeNotIncreasing();
        // slither-disable-next-line timestamp
        if (h.timeSeconds >= block.timestamp + maxClockDrift) revert HeaderFromFuture();
        if (_states[epoch][h.height].timestampNs != 0) revert AlreadyFinalized(h.height);
    }

    /// @dev Check 7: power of trusted validators that signed is > 1/3 of the trusted set.
    // slither-disable-next-line timestamp
    function _checkTrust(HeaderSubmission calldata sub, bytes32 trustedNextValidatorsHash)
        private
        pure
    {
        if (CometEncoding.validatorSetHash(sub.trustedValidators) != trustedNextValidatorsHash) {
            revert TrustedValidatorSetMismatch();
        }
        uint256 n = sub.commit.signatures.length;
        if (sub.trustedIndex.length != n) revert TrustedIndexInvalid(n);
        uint256 total = 0;
        for (uint256 j = 0; j < sub.trustedValidators.length; ++j) {
            total += sub.trustedValidators[j].power;
        }
        bool[] memory seen = new bool[](sub.trustedValidators.length);
        uint256 signed = 0;
        for (uint256 i = 0; i < n; ++i) {
            uint256 j = sub.trustedIndex[i];
            if (j == NO_INDEX || sub.commit.signatures[i].flag != FLAG_COMMIT) continue;
            if (j >= seen.length || seen[j]) revert TrustedIndexInvalid(i);
            if (sub.trustedValidators[j].pubKey != sub.validators[i].pubKey) {
                revert TrustedIndexInvalid(i);
            }
            seen[j] = true;
            signed += sub.trustedValidators[j].power;
        }
        if (signed * 3 <= total) revert InsufficientTrust();
    }

    /// @dev Checks 8 and 9: flags are valid, signature lengths match flags, and Commit power is
    /// > 2/3 of the set.
    function _checkQuorum(HeaderSubmission calldata sub) private pure {
        uint256 total = 0;
        uint256 signed = 0;
        for (uint256 i = 0; i < sub.validators.length; ++i) {
            uint256 power = sub.validators[i].power;
            total += power;
            CommitSig calldata cs = sub.commit.signatures[i];
            uint8 flag = cs.flag;
            if (flag == FLAG_ABSENT) {
                if (cs.signature.length != 0) revert InvalidSignatureLength(i);
            } else if (flag == FLAG_COMMIT || flag == FLAG_NIL) {
                if (cs.signature.length != 64) revert InvalidSignatureLength(i);
                if (flag == FLAG_COMMIT) signed += power;
            } else {
                revert InvalidFlag(i);
            }
        }
        if (signed * 3 <= total * 2) revert InsufficientQuorum();
    }
}

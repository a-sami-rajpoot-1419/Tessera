// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @notice Types, events and errors of the optimistic Tendermint light client (SPEC §6).
interface ITendermintLightClient {
    /// @notice A finalized header's state. `timestampNs` is the header time in Unix nanoseconds;
    /// zero means "no state at this height".
    struct ConsensusState {
        bytes32 appHash;
        bytes32 validatorsHash;
        bytes32 nextValidatorsHash;
        uint64 timestampNs;
    }

    /// @notice The header fields the contract computes leaves for, plus the RFC 6962 leaf hashes
    /// of the other eight, in header order: version, last_block_id, last_commit_hash, data_hash,
    /// consensus_hash, last_results_hash, evidence_hash, proposer_address (SPEC §6.3).
    struct Header {
        bytes chainId;
        uint64 height;
        uint64 timeSeconds;
        uint32 timeNanos;
        bytes32 validatorsHash;
        bytes32 nextValidatorsHash;
        bytes32 appHash;
        bytes32[8] otherLeaves;
    }

    /// @notice One commit signature. `flag` is CometBFT's BlockIDFlag: 1 absent, 2 commit, 3 nil.
    struct CommitSig {
        uint8 flag;
        uint64 timeSeconds;
        uint32 timeNanos;
        bytes signature;
    }

    struct Commit {
        uint32 round;
        bytes32 blockHash;
        uint32 partsTotal;
        bytes32 partsHash;
        CommitSig[] signatures;
    }

    struct Validator {
        bytes32 pubKey;
        uint64 power;
    }

    /// @notice See SPEC §6.2. `trustedValidators` and `trustedIndex` are used only for a
    /// non-adjacent header; `trustedIndex[i]` is the position of signature i's key in
    /// `trustedValidators`, or `type(uint256).max` for none.
    struct HeaderSubmission {
        Header header;
        Commit commit;
        Validator[] validators;
        Validator[] trustedValidators;
        uint256[] trustedIndex;
    }

    struct PendingHeader {
        bytes32 submissionHash;
        address submitter;
        uint64 height;
        uint64 deadline;
        uint64 epoch;
        ConsensusState state;
    }

    event HeaderSubmitted(
        bytes32 indexed pendingId,
        uint64 indexed height,
        address indexed submitter,
        uint64 trustedHeight,
        bytes32 headerHash,
        bytes32 appHash,
        uint64 deadline
    );
    /// @notice `abi.encode(trustedHeight, submission)`, the preimage of the pending header's
    /// `submissionHash`. A challenge must present exactly this submission, so it is published
    /// in a log: every RPC serves logs, whereas calldata does not hold the submission when a
    /// contract (or an EIP-7702 account) calls `submitHeader` internally.
    event SubmissionPublished(bytes32 indexed pendingId, bytes submission);
    event HeaderFinalized(bytes32 indexed pendingId, uint64 indexed height, bytes32 appHash);
    event HeaderRejected(bytes32 indexed pendingId, uint256 index, address indexed challenger);
    event HeaderDiscarded(bytes32 indexed pendingId);
    event Misbehaviour(bytes32 indexed pendingId, uint64 indexed height);
    /// @notice The guardian or the owner froze the client. A conflict emits `Misbehaviour` instead.
    event Frozen(address indexed by);
    /// @notice The client starts from this state: at deployment, and at every recovery, which
    /// drops all earlier states and pending headers.
    event Recovered(uint64 indexed height, bytes32 appHash);
    event GuardianSet(address indexed guardian);

    error ClientFrozen();
    error NotFinalized(uint64 height);
    error TrustedStateExpired(uint64 trustedHeight);
    error ChainIdMismatch();
    error HeightNotIncreasing();
    error TimeNotIncreasing();
    error HeaderFromFuture();
    error AlreadyFinalized(uint64 height);
    error HeaderHashMismatch(bytes32 computed, bytes32 committed);
    error ValidatorSetMismatch();
    error SignatureCountMismatch();
    error InvalidFlag(uint256 index);
    error InvalidSignatureLength(uint256 index);
    error TrustedValidatorSetMismatch();
    error TrustedIndexInvalid(uint256 index);
    error InsufficientTrust();
    error InsufficientQuorum();
    error SubmissionTooLarge(uint256 size);
    error DuplicatePending(bytes32 pendingId);
    error UnknownPending(bytes32 pendingId);
    error ChallengeWindowClosed();
    error ChallengeWindowOpen();
    error SubmissionMismatch();
    error NotCommitSignature(uint256 index);
    error SignatureValid(uint256 index);
    error RecoveryNotNeeded();
    error NotGuardianOrOwner();
    error InvalidParameter();
}

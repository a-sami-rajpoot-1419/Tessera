// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { IERC20 } from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import { SafeERC20 } from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";
import { Ownable, Ownable2Step } from "@openzeppelin/contracts/access/Ownable2Step.sol";
import { Pausable } from "@openzeppelin/contracts/utils/Pausable.sol";
import { IApp } from "./interfaces/IApp.sol";
import { TesseraOutbox } from "./TesseraOutbox.sol";
import { RateLimit } from "./libraries/RateLimit.sol";
import { TusdcPayload } from "./libraries/TusdcPayload.sol";

/// @title BridgeVault
/// @notice Sepolia side of the tUSDC bridge (SPEC §8). Locks tUSDC and sends a message to
/// Neutron's bridge-mint; releases tUSDC when a proven message from bridge-mint is executed.
contract BridgeVault is IApp, Ownable2Step, Pausable {
    using SafeERC20 for IERC20;
    using RateLimit for RateLimit.Bucket;

    IERC20 public immutable token;
    TesseraOutbox public immutable outbox;
    address public immutable inbox;
    bytes32 public immutable remoteDomain;

    /// @notice Neutron bridge-mint address. Set once, after bridge-mint is instantiated.
    bytes32 public remoteApp;
    address public guardian;
    RateLimit.Bucket internal _bucket;

    event Locked(bytes32 indexed id, address indexed sender, uint256 amount, uint256 fee);
    event Released(
        address indexed recipient, uint256 amount, address indexed executor, uint256 fee
    );
    event RemoteAppSet(bytes32 remoteApp);
    event GuardianSet(address indexed guardian);
    event RateLimitSet(uint128 capacity);

    error NotInbox();
    error UnknownSource();
    error RemoteAppAlreadySet();
    error RemoteAppNotSet();
    error NotGuardianOrOwner();
    error ZeroValue();

    constructor(
        IERC20 token_,
        TesseraOutbox outbox_,
        address inbox_,
        bytes32 remoteDomain_,
        address owner_,
        address guardian_,
        uint128 rateLimitCapacity_
    ) Ownable(owner_) {
        if (
            address(token_) == address(0) || address(outbox_) == address(0) || inbox_ == address(0)
                || guardian_ == address(0)
        ) revert ZeroValue();
        token = token_;
        outbox = outbox_;
        inbox = inbox_;
        remoteDomain = remoteDomain_;
        guardian = guardian_;
        _bucket.setCapacity(rateLimitCapacity_);
        _bucket.available = rateLimitCapacity_;
        emit GuardianSet(guardian_);
        emit RateLimitSet(rateLimitCapacity_);
    }

    // ── Sepolia → Neutron
    // ──────────────────────────────────────────────────

    /// @notice Lock `amount` tUSDC for `recipient` on Neutron. `fee` (at most 1% of `amount`)
    /// goes to whoever executes the message on Neutron; the recipient gets `amount - fee`.
    function lock(uint256 amount, uint256 fee, uint8 recipientLength, bytes32 recipient)
        external
        whenNotPaused
        returns (bytes32 id)
    {
        bytes32 dst = remoteApp;
        if (dst == bytes32(0)) revert RemoteAppNotSet();
        TusdcPayload.Transfer memory t =
            TusdcPayload.Transfer(recipientLength, recipient, amount, fee);
        TusdcPayload.checkBounds(t);
        token.safeTransferFrom(msg.sender, address(this), amount);
        // The event needs the id the outbox assigns. The outbox is our own immutable
        // contract and makes no external calls, so there is no reentry path.
        id = outbox.send(remoteDomain, dst, TusdcPayload.encode(t));
        // slither-disable-next-line reentrancy-events
        emit Locked(id, msg.sender, amount, fee);
    }

    // ── Neutron → Sepolia
    // ──────────────────────────────────────────────────

    /// @inheritdoc IApp
    function onMessage(bytes32 srcDomain, bytes32 srcApp, bytes calldata payload, address executor)
        external
        whenNotPaused
    {
        if (msg.sender != inbox) revert NotInbox();
        if (srcDomain != remoteDomain || srcApp != remoteApp || srcApp == bytes32(0)) {
            revert UnknownSource();
        }
        TusdcPayload.Transfer memory t = TusdcPayload.decode(payload);
        TusdcPayload.checkBounds(t);
        address recipient = TusdcPayload.evmRecipient(t);
        _bucket.consume(t.amount);
        token.safeTransfer(recipient, t.amount - t.fee);
        if (t.fee != 0) token.safeTransfer(executor, t.fee);
        emit Released(recipient, t.amount - t.fee, executor, t.fee);
    }

    // ── Administration
    // ─────────────────────────────────────────────────────

    function setRemoteApp(bytes32 remoteApp_) external onlyOwner {
        if (remoteApp != bytes32(0)) revert RemoteAppAlreadySet();
        if (remoteApp_ == bytes32(0)) revert ZeroValue();
        remoteApp = remoteApp_;
        emit RemoteAppSet(remoteApp_);
    }

    function setGuardian(address guardian_) external onlyOwner {
        if (guardian_ == address(0)) revert ZeroValue();
        guardian = guardian_;
        emit GuardianSet(guardian_);
    }

    function setRateLimit(uint128 capacity) external onlyOwner {
        _bucket.setCapacity(capacity);
        emit RateLimitSet(capacity);
    }

    /// @notice The guardian or the owner can pause; only the owner can unpause.
    function pause() external {
        if (msg.sender != guardian && msg.sender != owner()) revert NotGuardianOrOwner();
        _pause();
    }

    function unpause() external onlyOwner {
        _unpause();
    }

    /// @notice Amount that can be released right now.
    function rateLimitAvailable() external view returns (uint256) {
        return _bucket.current();
    }

    function rateLimitCapacity() external view returns (uint256) {
        return _bucket.capacity;
    }
}

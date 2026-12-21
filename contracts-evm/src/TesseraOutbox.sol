// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Ownable, Ownable2Step } from "@openzeppelin/contracts/access/Ownable2Step.sol";
import { Message, MessageLib } from "./libraries/Message.sol";

/// @title TesseraOutbox
/// @notice Assigns nonces and writes message commitments that the Neutron inbox proves with a
/// Merkle-Patricia storage proof (SPEC §5.1). The commitment slot is fixed by ERC-7201, so it
/// does not depend on the compiler's storage layout.
contract TesseraOutbox is Ownable2Step {
    /// @custom:storage-location erc7201:tessera.storage.Outbox
    struct OutboxStorage {
        mapping(bytes32 messageId => uint256) commitments;
        uint64 nonce;
    }

    /// @dev keccak256(abi.encode(uint256(keccak256("tessera.storage.Outbox")) - 1)) &
    /// ~bytes32(uint256(0xff)). Pinned by test-vectors/messages.json.
    bytes32 internal constant STORAGE_LOCATION =
        0x4b64ee5fb91616de713c69291232571dc49e68e781e8e6926d50f69c030d5300;

    bytes32 public immutable localDomain;
    mapping(address app => bool) public isApp;

    event AppSet(address indexed app, bool enabled);
    event MessageSent(bytes32 indexed id, Message message);

    error NotApp();
    error PayloadTooLarge();
    error ZeroAddress();

    constructor(bytes32 localDomain_, address owner_) Ownable(owner_) {
        localDomain = localDomain_;
    }

    function setApp(address app, bool enabled) external onlyOwner {
        if (app == address(0)) revert ZeroAddress();
        isApp[app] = enabled;
        emit AppSet(app, enabled);
    }

    /// @notice Send a message from the calling application.
    function send(bytes32 dstDomain, bytes32 dstApp, bytes calldata payload)
        external
        returns (bytes32 id)
    {
        if (!isApp[msg.sender]) revert NotApp();
        if (payload.length > MessageLib.MAX_PAYLOAD) revert PayloadTooLarge();
        OutboxStorage storage $ = _storage();
        Message memory m = Message({
            version: MessageLib.VERSION,
            srcDomain: localDomain,
            srcApp: MessageLib.toBytes32(msg.sender),
            nonce: $.nonce++,
            dstDomain: dstDomain,
            dstApp: dstApp,
            payload: payload
        });
        id = MessageLib.id(m);
        $.commitments[id] = 1;
        emit MessageSent(id, m);
    }

    function commitments(bytes32 id) external view returns (uint256) {
        return _storage().commitments[id];
    }

    function nonce() external view returns (uint64) {
        return _storage().nonce;
    }

    /// @dev ERC-7201 namespaced storage; the slot is pinned by a test.
    // slither-disable-next-line assembly
    function _storage() private pure returns (OutboxStorage storage $) {
        assembly ("memory-safe") {
            $.slot := STORAGE_LOCATION
        }
    }
}

// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { ReentrancyGuard } from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";
import { Message, MessageLib } from "./libraries/Message.sol";
import { Ics23 } from "./libraries/Ics23.sol";
import { IApp } from "./interfaces/IApp.sol";
import { ILightClient } from "./interfaces/ILightClient.sol";

/// @title TesseraInbox
/// @notice Executes Neutron → Sepolia messages whose commitment is proven with an ICS23 proof
/// against an app hash finalized by the Tendermint light client (SPEC §6.7). Execution is
/// permissionless; the caller is passed to the app as the executor and earns the message fee.
contract TesseraInbox is ReentrancyGuard {
    bytes32 public immutable localDomain;
    bytes32 public immutable remoteDomain;
    /// @notice The Neutron outbox contract's 32-byte canonical address.
    bytes32 public immutable remoteOutbox;
    ILightClient public immutable lightClient;

    mapping(bytes32 id => bool) public executed;

    event MessageExecuted(bytes32 indexed id, address indexed executor);

    error AlreadyExecuted(bytes32 id);
    error WrongVersion();
    error WrongSource();
    error WrongDestination();
    error PayloadTooLarge();
    error NotEvmAddress(bytes32 app);

    constructor(
        bytes32 localDomain_,
        bytes32 remoteDomain_,
        bytes32 remoteOutbox_,
        ILightClient lightClient_
    ) {
        localDomain = localDomain_;
        remoteDomain = remoteDomain_;
        remoteOutbox = remoteOutbox_;
        lightClient = lightClient_;
    }

    /// @param m The message, as emitted by the Neutron outbox.
    /// @param height A finalized header height. The proof is from an abci_query at height - 1.
    /// @param proof ICS23 proof of the commitment `0x01 ‖ id` → `0x01` in the outbox's store.
    function execute(Message calldata m, uint64 height, Ics23.WasmProof calldata proof)
        external
        nonReentrant
    {
        if (m.version != MessageLib.VERSION) revert WrongVersion();
        if (m.srcDomain != remoteDomain) revert WrongSource();
        if (m.dstDomain != localDomain) revert WrongDestination();
        if (m.payload.length > MessageLib.MAX_PAYLOAD) revert PayloadTooLarge();
        if (uint256(m.dstApp) >> 160 != 0) revert NotEvmAddress(m.dstApp);

        bytes32 id = MessageLib.id(m);
        if (executed[id]) revert AlreadyExecuted(id);

        bytes32 appHash = lightClient.finalizedAppHash(height);
        Ics23.verifyWasmMembership(proof, appHash, commitmentKey(id), hex"01");

        executed[id] = true;
        emit MessageExecuted(id, msg.sender);
        IApp(address(uint160(uint256(m.dstApp))))
            .onMessage(m.srcDomain, m.srcApp, m.payload, msg.sender);
    }

    /// @notice IAVL key of a commitment in the wasm store: 0x03 ‖ outbox ‖ 0x01 ‖ id (SPEC
    /// §5.2).
    function commitmentKey(bytes32 id) public view returns (bytes memory) {
        return abi.encodePacked(uint8(0x03), remoteOutbox, uint8(0x01), id);
    }
}

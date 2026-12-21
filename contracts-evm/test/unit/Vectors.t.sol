// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { Message, MessageLib } from "../../src/libraries/Message.sol";
import { TusdcPayload } from "../../src/libraries/TusdcPayload.sol";
import { TesseraInbox } from "../../src/TesseraInbox.sol";
import { ILightClient } from "../../src/interfaces/ILightClient.sol";

/// @notice The Solidity implementation reproduces test-vectors/messages.json, which is generated
/// independently with go-ethereum (tools/fixturegen vectors). Rust checks the same file.
contract VectorsTest is Test {
    string internal json;

    function setUp() public {
        json = vm.readFile("../test-vectors/messages.json");
    }

    function _msg(string memory at) internal view returns (Message memory m) {
        m.version = uint8(vm.parseJsonUint(json, string.concat(at, ".version")));
        m.srcDomain = vm.parseJsonBytes32(json, string.concat(at, ".src_domain"));
        m.srcApp = vm.parseJsonBytes32(json, string.concat(at, ".src_app"));
        m.nonce = uint64(vm.parseUint(vm.parseJsonString(json, string.concat(at, ".nonce"))));
        m.dstDomain = vm.parseJsonBytes32(json, string.concat(at, ".dst_domain"));
        m.dstApp = vm.parseJsonBytes32(json, string.concat(at, ".dst_app"));
        m.payload = vm.parseJsonBytes(json, string.concat(at, ".payload"));
    }

    function test_domains() public view {
        string[4] memory caip2 =
            ["eip155:11155111", "cosmos:pion-1", "eip155:31337", "cosmos:tessera-local-1"];
        for (uint256 i = 0; i < caip2.length; i++) {
            string memory at = string.concat(".domains[", vm.toString(i), "]");
            assertEq(vm.parseJsonString(json, string.concat(at, ".caip2")), caip2[i]);
            assertEq(
                keccak256(bytes(caip2[i])), vm.parseJsonBytes32(json, string.concat(at, ".domain"))
            );
        }
    }

    function test_outboxStorageBase() public view {
        bytes32 base = keccak256(abi.encode(uint256(keccak256("tessera.storage.Outbox")) - 1))
            & ~bytes32(uint256(0xff));
        assertEq(base, vm.parseJsonBytes32(json, ".outbox_storage_base"));
    }

    function test_messageIdsAndCommitmentKeys() public {
        bytes32 base = vm.parseJsonBytes32(json, ".outbox_storage_base");
        bytes32 neutronOutbox = vm.parseJsonBytes32(json, ".neutron_outbox");
        TesseraInbox inbox =
            new TesseraInbox(bytes32(0), bytes32(0), neutronOutbox, ILightClient(address(1)));
        for (uint256 i = 0; i < 5; i++) {
            string memory at = string.concat(".messages[", vm.toString(i), "]");
            Message memory m = _msg(string.concat(at, ".message"));
            bytes memory pre = abi.encode(
                m.version,
                m.srcDomain,
                m.srcApp,
                m.nonce,
                m.dstDomain,
                m.dstApp,
                keccak256(m.payload)
            );
            assertEq(pre, vm.parseJsonBytes(json, string.concat(at, ".preimage")));
            bytes32 id = MessageLib.id(m);
            assertEq(id, vm.parseJsonBytes32(json, string.concat(at, ".id")));
            bytes32 slot = keccak256(abi.encode(id, base));
            assertEq(slot, vm.parseJsonBytes32(json, string.concat(at, ".sepolia_slot")));
            assertEq(
                keccak256(abi.encode(slot)),
                vm.parseJsonBytes32(json, string.concat(at, ".sepolia_storage_trie_key"))
            );
            assertEq(
                inbox.commitmentKey(id),
                vm.parseJsonBytes(json, string.concat(at, ".neutron_iavl_key"))
            );
        }
    }

    function test_payloads() public view {
        for (uint256 i = 0; i < 5; i++) {
            string memory at = string.concat(".payloads[", vm.toString(i), "]");
            TusdcPayload.Transfer memory t;
            t.recipientLength =
                uint8(vm.parseJsonUint(json, string.concat(at, ".recipient_length")));
            t.recipient = vm.parseJsonBytes32(json, string.concat(at, ".recipient"));
            t.amount = vm.parseUint(vm.parseJsonString(json, string.concat(at, ".amount")));
            t.fee = vm.parseUint(vm.parseJsonString(json, string.concat(at, ".fee")));
            assertEq(TusdcPayload.encode(t), vm.parseJsonBytes(json, string.concat(at, ".payload")));
            TusdcPayload.checkBounds(t); // every vector is a valid transfer
        }
    }
}

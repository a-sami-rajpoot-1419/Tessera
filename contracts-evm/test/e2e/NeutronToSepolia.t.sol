// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { IERC20 } from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import { TUSDC } from "../../src/TUSDC.sol";
import { TesseraOutbox } from "../../src/TesseraOutbox.sol";
import { TesseraInbox } from "../../src/TesseraInbox.sol";
import { BridgeVault } from "../../src/BridgeVault.sol";
import { Ics23 } from "../../src/libraries/Ics23.sol";
import { Message, MessageLib } from "../../src/libraries/Message.sol";
import { ILightClient } from "../../src/interfaces/ILightClient.sol";
import { MockLightClient } from "../helpers/MockLightClient.sol";
import { Fixtures } from "../helpers/Fixtures.sol";

/// @notice Neutron → Sepolia with real bytes end to end. The fixture is a real
/// bridge-mint burn on the Neutron v11 devnet, its outbox commitment and the
/// ICS23 proof from abci_query (scripts/fixtures/neutron-burn-proof.sh). Only
/// the Tendermint light client is a stand-in that returns the recorded app hash.
contract NeutronToSepoliaTest is Test {
    string internal constant FIXTURE = "test/fixtures/e2e/neutron-burn.json";
    bytes32 internal constant LOCAL = keccak256("eip155:31337");

    TUSDC internal token;
    MockLightClient internal lc;
    TesseraOutbox internal outbox;
    TesseraInbox internal inbox;
    BridgeVault internal vault;

    Message internal m;
    uint64 internal height;
    bytes32 internal appHash;
    address internal recipient;
    address internal executor = makeAddr("executor");
    address internal user = makeAddr("user");

    function setUp() public virtual {
        string memory json = vm.readFile(FIXTURE);
        m.version = uint8(vm.parseJsonUint(json, ".extra.message.version"));
        m.srcDomain = vm.parseJsonBytes32(json, ".extra.message.src_domain");
        m.srcApp = vm.parseJsonBytes32(json, ".extra.message.src_app");
        m.nonce = uint64(vm.parseJsonUint(json, ".extra.message.nonce"));
        m.dstDomain = vm.parseJsonBytes32(json, ".extra.message.dst_domain");
        m.dstApp = vm.parseJsonBytes32(json, ".extra.message.dst_app");
        m.payload = vm.parseJsonBytes(json, ".extra.message.payload");
        recipient = vm.parseJsonAddress(json, ".extra.recipient");
        bytes32 remoteOutbox = vm.parseJsonBytes32(json, ".contract_address");
        height = uint64(vm.parseJsonUint(json, ".app_hash_height"));
        appHash = vm.parseJsonBytes32(json, ".app_hash");

        // Deployment order fixes the vault address the fixture sends to (nonce 5).
        token = new TUSDC();
        lc = new MockLightClient();
        outbox = new TesseraOutbox(LOCAL, address(this));
        inbox = new TesseraInbox(LOCAL, m.srcDomain, remoteOutbox, ILightClient(address(lc)));
        vault = new BridgeVault(
            IERC20(address(token)),
            outbox,
            address(inbox),
            m.srcDomain,
            address(this),
            address(this),
            100_000e18
        );
        assertEq(
            bytes32(uint256(uint160(address(vault)))),
            m.dstApp,
            "vault address changed: update the fixture script"
        );
        outbox.setApp(address(vault), true);
        vault.setRemoteApp(m.srcApp);
        lc.set(height, appHash);

        // Lock 1000 tUSDC so the vault holds funds to release.
        vm.startPrank(user);
        token.claim();
        token.approve(address(vault), 1000e18);
        vault.lock(1000e18, 0, 20, bytes32(bytes20(keccak256("neutron-user"))));
        vm.stopPrank();
    }

    function _proof() internal view returns (Ics23.WasmProof memory) {
        return Fixtures.wasmProof(FIXTURE).proof;
    }

    function test_realBurnReleasesOnce() public {
        assertEq(MessageLib.id(m), vm.parseJsonBytes32(vm.readFile(FIXTURE), ".extra.id"));
        vm.prank(executor);
        inbox.execute(m, height, _proof());
        assertEq(token.balanceOf(recipient), 198e18);
        assertEq(token.balanceOf(executor), 2e18);
        assertEq(token.balanceOf(address(vault)), 800e18);
        assertTrue(inbox.executed(MessageLib.id(m)));

        vm.expectRevert(
            abi.encodeWithSelector(TesseraInbox.AlreadyExecuted.selector, MessageLib.id(m))
        );
        inbox.execute(m, height, _proof());
    }

    function test_tamperedMessageFailsProof() public {
        Ics23.WasmProof memory p = _proof();
        Message memory t = m;
        t.payload[127] = bytes1(uint8(t.payload[127]) ^ 1); // fee + 1 wei
        vm.expectRevert();
        inbox.execute(t, height, p);

        t = m;
        t.nonce = m.nonce + 1;
        vm.expectRevert();
        inbox.execute(t, height, p);
        assertEq(token.balanceOf(recipient), 0);
    }

    function test_wrongAppHashOrHeight() public {
        Ics23.WasmProof memory p = _proof();
        lc.set(height, bytes32(uint256(appHash) ^ 1));
        vm.expectRevert(Ics23.RootMismatch.selector);
        inbox.execute(m, height, p);

        vm.expectRevert(abi.encodeWithSelector(MockLightClient.NotFinalized.selector, height + 1));
        inbox.execute(m, height + 1, p);
    }

    function test_frozenClientBlocksExecution() public {
        lc.setFrozen(true);
        Ics23.WasmProof memory p = _proof();
        vm.expectRevert(MockLightClient.Frozen.selector);
        inbox.execute(m, height, p);
    }

    function test_wrongDomainsRejected() public {
        Ics23.WasmProof memory p = _proof();
        Message memory t = m;
        t.srcDomain = keccak256("cosmos:other-1");
        vm.expectRevert(TesseraInbox.WrongSource.selector);
        inbox.execute(t, height, p);
        t = m;
        t.dstDomain = keccak256("eip155:1");
        vm.expectRevert(TesseraInbox.WrongDestination.selector);
        inbox.execute(t, height, p);
    }

    function test_malformedMessagesRejectedBeforeProof() public {
        Ics23.WasmProof memory p = _proof();
        Message memory t = m;
        t.version = 2;
        vm.expectRevert(TesseraInbox.WrongVersion.selector);
        inbox.execute(t, height, p);

        t = m;
        t.payload = new bytes(1025);
        vm.expectRevert(TesseraInbox.PayloadTooLarge.selector);
        inbox.execute(t, height, p);

        t = m;
        t.dstApp = bytes32(uint256(1) << 160) | m.dstApp;
        vm.expectRevert(abi.encodeWithSelector(TesseraInbox.NotEvmAddress.selector, t.dstApp));
        inbox.execute(t, height, p);
    }

    function test_proofForAnotherOutboxRejected() public {
        // Same proof, but an inbox that trusts a different Neutron outbox.
        TesseraInbox other =
            new TesseraInbox(LOCAL, m.srcDomain, bytes32(uint256(1)), ILightClient(address(lc)));
        Ics23.WasmProof memory p = _proof();
        vm.expectRevert(Ics23.KeyMismatch.selector);
        other.execute(m, height, p);
    }
}

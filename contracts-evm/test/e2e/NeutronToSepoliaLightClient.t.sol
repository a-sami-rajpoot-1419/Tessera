// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Test } from "forge-std/Test.sol";
import { IERC20 } from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import { TUSDC } from "../../src/TUSDC.sol";
import { TesseraOutbox } from "../../src/TesseraOutbox.sol";
import { TesseraInbox } from "../../src/TesseraInbox.sol";
import { BridgeVault } from "../../src/BridgeVault.sol";
import { TendermintLightClient } from "../../src/TendermintLightClient.sol";
import { BondManager } from "../../src/BondManager.sol";
import { ITendermintLightClient as T } from "../../src/interfaces/ITendermintLightClient.sol";
import { ILightClient } from "../../src/interfaces/ILightClient.sol";
import { Ics23 } from "../../src/libraries/Ics23.sol";
import { Message, MessageLib } from "../../src/libraries/Message.sol";
import { CometFixture } from "../helpers/CometFixture.sol";
import { CometHarness } from "../helpers/CometHarness.sol";
import { Fixtures } from "../helpers/Fixtures.sol";

/// @notice Neutron → Sepolia with nothing stood in. A real bridge-mint burn on the Neutron v11
/// devnet (scripts/fixtures/neutron-burn-proof.sh) is released on Sepolia only after the real
/// header that commits to it passes the optimistic light client: a bonded relayer submits it,
/// a watcher's challenge of every signature fails because each is a real validator signature,
/// the window passes, and the Inbox verifies the ICS23 proof against the finalized app hash.
abstract contract NeutronToSepoliaLightClientSetup is Test {
    string internal constant BURN = "test/fixtures/e2e/neutron-burn.json";
    bytes32 internal constant LOCAL = keccak256("eip155:31337");
    uint64 internal constant W = 60;

    TUSDC internal token;
    TendermintLightClient internal lc;
    TesseraOutbox internal outbox;
    TesseraInbox internal inbox;
    BridgeVault internal vault;

    uint64 internal trustedHeight;
    uint64 internal height;
    Message internal m;
    address internal recipient;
    address internal relayer = makeAddr("relayer");
    address internal watcher = makeAddr("watcher");
    address internal executor = makeAddr("executor");

    function setUp() public {
        string memory json = vm.readFile(BURN);
        m.version = uint8(vm.parseJsonUint(json, ".extra.message.version"));
        m.srcDomain = vm.parseJsonBytes32(json, ".extra.message.src_domain");
        m.srcApp = vm.parseJsonBytes32(json, ".extra.message.src_app");
        m.nonce = uint64(vm.parseJsonUint(json, ".extra.message.nonce"));
        m.dstDomain = vm.parseJsonBytes32(json, ".extra.message.dst_domain");
        m.dstApp = vm.parseJsonBytes32(json, ".extra.message.dst_app");
        m.payload = vm.parseJsonBytes(json, ".extra.message.payload");
        recipient = vm.parseJsonAddress(json, ".extra.recipient");

        CometFixture.Fx memory header = CometFixture.load("devnet-adjacent");
        trustedHeight = header.trustedHeight;
        height = header.height;
        assertEq(header.height, vm.parseJsonUint(json, ".app_hash_height"), "header height");
        assertEq(header.appHash, vm.parseJsonBytes32(json, ".app_hash"), "header app hash");

        // Same deployment order as the fixture script: the vault is this contract's 5th.
        token = new TUSDC();
        lc = new TendermintLightClient(
            header.chainId,
            20 minutes,
            10,
            W,
            0.01 ether,
            header.trustedHeight,
            header.trusted,
            address(this),
            address(this)
        );
        outbox = new TesseraOutbox(LOCAL, address(this));
        inbox = new TesseraInbox(
            LOCAL,
            m.srcDomain,
            vm.parseJsonBytes32(json, ".contract_address"),
            ILightClient(address(lc))
        );
        vault = new BridgeVault(
            IERC20(address(token)),
            outbox,
            address(inbox),
            m.srcDomain,
            address(this),
            address(this),
            100_000e18
        );
        assertEq(bytes32(uint256(uint160(address(vault)))), m.dstApp, "vault address");
        outbox.setApp(address(vault), true);
        vault.setRemoteApp(m.srcApp);

        address user = makeAddr("user");
        vm.startPrank(user);
        token.claim();
        token.approve(address(vault), 1000e18);
        vault.lock(1000e18, 0, 20, bytes32(bytes20(keccak256("neutron-user"))));
        vm.stopPrank();

        vm.deal(relayer, 1 ether);
        BondManager bonds = lc.bonds(); // read first: a prank applies to the next call only
        vm.prank(relayer);
        bonds.deposit{ value: 1 ether }();
        vm.warp(header.timeNs / 1e9 + 1);
    }
}

contract NeutronToSepoliaLightClientTest is NeutronToSepoliaLightClientSetup {
    function test_realBurnReleasedThroughRealLightClient() public {
        Ics23.WasmProof memory proof = Fixtures.wasmProof(BURN).proof;
        T.HeaderSubmission memory sub = CometFixture.sub(CometFixture.load("devnet-adjacent"));

        vm.prank(relayer);
        bytes32 id = lc.submitHeader(trustedHeight, sub);

        // Not executable while the header is pending.
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, height));
        inbox.execute(m, height, proof);

        // A watcher cannot reject a real header: every signature verifies on-chain.
        for (uint256 i = 0; i < sub.commit.signatures.length; ++i) {
            if (sub.commit.signatures[i].flag != 2) continue;
            vm.prank(watcher);
            vm.expectRevert(abi.encodeWithSelector(T.SignatureValid.selector, i));
            lc.challengeSignature(id, trustedHeight, sub, i);
        }

        vm.warp(block.timestamp + W);
        lc.finalize(id);

        vm.prank(executor);
        inbox.execute(m, height, proof);
        assertEq(token.balanceOf(recipient), 198e18);
        assertEq(token.balanceOf(executor), 2e18);
        assertEq(token.balanceOf(address(vault)), 800e18);
        assertEq(lc.bonds().accountOf(relayer).locked, 0);

        vm.expectRevert(
            abi.encodeWithSelector(TesseraInbox.AlreadyExecuted.selector, MessageLib.id(m))
        );
        inbox.execute(m, height, proof);
    }

    function test_forgedAppHashCannotReleaseFunds() public {
        // A relayer claims a different app hash for the same height. The header hash changes, so
        // every real signature is now over a different block: the first challenge rejects it.
        T.HeaderSubmission memory sub = CometFixture.sub(CometFixture.load("devnet-adjacent"));
        sub.header.appHash = keccak256("attacker state");
        sub.commit.blockHash = new CometHarness().headerHash(sub.header);
        vm.prank(relayer);
        bytes32 id = lc.submitHeader(trustedHeight, sub);
        vm.prank(watcher);
        lc.challengeSignature(id, trustedHeight, sub, 0);
        assertEq(lc.bonds().accountOf(watcher).balance, 0.005 ether);

        vm.warp(block.timestamp + W);
        vm.expectRevert(abi.encodeWithSelector(T.NotFinalized.selector, height));
        inbox.execute(m, height, Fixtures.wasmProof(BURN).proof);
        assertEq(token.balanceOf(recipient), 0);
    }
}

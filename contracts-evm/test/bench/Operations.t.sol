// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { TUSDC } from "../../src/TUSDC.sol";
import { BridgeVault } from "../../src/BridgeVault.sol";
import { BondManager } from "../../src/BondManager.sol";
import { TesseraInbox } from "../../src/TesseraInbox.sol";
import { TendermintLightClient } from "../../src/TendermintLightClient.sol";
import { ITendermintLightClient as T } from "../../src/interfaces/ITendermintLightClient.sol";
import { Ics23 } from "../../src/libraries/Ics23.sol";
import { CometFixture } from "../helpers/CometFixture.sol";
import { Fixtures } from "../helpers/Fixtures.sol";
import { NeutronToSepoliaLightClientSetup } from "../e2e/NeutronToSepoliaLightClient.t.sol";

/// @notice Gas of every Sepolia operation of a transfer and of a relayer, on the path with
/// nothing stood in: the real 4-validator devnet header, the real light client and the real
/// ICS23 proof of a devnet burn. Each operation is sent with the calldata a wallet would send,
/// and its gas is recorded in snapshots/operations.json. Foundry's figure is the transaction's
/// gas used (base, calldata and execution); scripts/bench/gas-method.sh checks that against an
/// anvil node's receipts. Storage starts as a first-time user or relayer
/// meets it: their own slots empty, the contracts' shared slots already written by others.
contract OperationsBench is NeutronToSepoliaLightClientSetup {
    string internal constant GROUP = "operations";

    function _measure(string memory op, address from, address to, uint256 value, bytes memory data)
        internal
        returns (bool ok)
    {
        (ok,) = _call(op, from, to, value, data);
    }

    function _call(string memory op, address from, address to, uint256 value, bytes memory data)
        internal
        returns (bool ok, bytes memory ret)
    {
        vm.prank(from);
        (ok, ret) = to.call{ value: value }(data);
        vm.snapshotGasLastCall(GROUP, op);
    }

    function test_gasUserOperations() public {
        address user2 = makeAddr("user2");
        assertTrue(_measure("claim", user2, address(token), 0, abi.encodeCall(TUSDC.claim, ())));
        assertTrue(
            _measure(
                "approve",
                user2,
                address(token),
                0,
                abi.encodeWithSignature("approve(address,uint256)", address(vault), 200e18)
            )
        );
        assertTrue(
            _measure(
                "lock",
                user2,
                address(vault),
                0,
                abi.encodeCall(
                    BridgeVault.lock, (200e18, 2e18, 20, bytes32(bytes20(keccak256("n2"))))
                )
            )
        );
    }

    function test_gasRelayerOperations() public {
        address relayer2 = makeAddr("relayer2");
        vm.deal(relayer2, 1 ether);
        BondManager bonds = lc.bonds();
        assertTrue(
            _measure(
                "deposit", relayer2, address(bonds), 1 ether, abi.encodeCall(bonds.deposit, ())
            )
        );
        assertTrue(
            _measure(
                "requestWithdrawal",
                relayer2,
                address(bonds),
                0,
                abi.encodeCall(bonds.requestWithdrawal, (1 ether))
            )
        );
        vm.warp(block.timestamp + bonds.withdrawalDelay());
        assertTrue(
            _measure("withdraw", relayer2, address(bonds), 0, abi.encodeCall(bonds.withdraw, ()))
        );
    }

    /// One Neutron → Sepolia delivery: the header, a failed challenge of a valid signature
    /// (what a disputing watcher pays), the finalize, and the execute with the ICS23 proof.
    function test_gasDelivery() public {
        T.HeaderSubmission memory sub = CometFixture.sub(CometFixture.load("devnet-adjacent"));
        bytes memory submit =
            abi.encodeCall(TendermintLightClient.submitHeader, (trustedHeight, sub));
        (bool ok, bytes memory ret) = _call("submitHeader_devnet4", relayer, address(lc), 0, submit);
        assertTrue(ok);
        bytes32 id = abi.decode(ret, (bytes32));

        uint256 signed = 0;
        while (sub.commit.signatures[signed].flag != 2) ++signed;
        assertFalse(
            _measure(
                "challengeSignature_valid_devnet4",
                watcher,
                address(lc),
                0,
                abi.encodeCall(
                    TendermintLightClient.challengeSignature, (id, trustedHeight, sub, signed)
                )
            ),
            "a valid signature cannot be challenged"
        );

        vm.warp(block.timestamp + W);
        assertTrue(
            _measure(
                "finalize",
                executor,
                address(lc),
                0,
                abi.encodeCall(TendermintLightClient.finalize, (id))
            )
        );

        Ics23.WasmProof memory proof = Fixtures.wasmProof(BURN).proof;
        assertTrue(
            _measure(
                "execute_neutron_burn",
                executor,
                address(inbox),
                0,
                abi.encodeCall(TesseraInbox.execute, (m, height, proof))
            )
        );
        assertEq(token.balanceOf(recipient), 198e18);
    }
}

// SPDX-License-Identifier: MIT
pragma solidity 0.8.24;

import { Script } from "forge-std/Script.sol";
import { SafeCast } from "@openzeppelin/contracts/utils/math/SafeCast.sol";
import { TUSDC } from "../src/TUSDC.sol";
import { TesseraOutbox } from "../src/TesseraOutbox.sol";
import { TesseraInbox } from "../src/TesseraInbox.sol";
import { BridgeVault } from "../src/BridgeVault.sol";
import { TendermintLightClient } from "../src/TendermintLightClient.sol";
import { ITendermintLightClient } from "../src/interfaces/ITendermintLightClient.sol";
import { ILightClient } from "../src/interfaces/ILightClient.sol";

/// @notice Deploys the Sepolia side of a Tessera deployment (SPEC §3). Every parameter comes
/// from the environment, so one script serves the local anvil and a public testnet; the
/// caller records the addresses from the broadcast file in deployments/<network>.json.
///
/// The light client starts from a Neutron consensus state the deployer read and checked
/// (weak subjectivity, SPEC §6.1). The vault's remote app (the Neutron bridge-mint) does not
/// exist yet when this runs; the deployer sets it afterwards with `setRemoteApp`.
contract Deploy is Script {
    struct Params {
        string neutronChainId;
        bytes32 neutronOutbox;
        uint64 trustingPeriod;
        uint64 maxClockDrift;
        uint64 challengeWindow;
        uint256 minBond;
        uint128 rateLimit;
        uint64 trustedHeight;
        ITendermintLightClient.ConsensusState trusted;
    }

    // forge-lint: disable-next-line(internal-function-used-once)
    function params() internal view returns (Params memory p) {
        p.neutronChainId = vm.envString("NEUTRON_CHAIN_ID");
        p.neutronOutbox = vm.envBytes32("NEUTRON_OUTBOX");
        p.trustingPeriod = SafeCast.toUint64(vm.envUint("TM_TRUSTING_PERIOD"));
        p.maxClockDrift = SafeCast.toUint64(vm.envUint("TM_MAX_CLOCK_DRIFT"));
        p.challengeWindow = SafeCast.toUint64(vm.envUint("TM_CHALLENGE_WINDOW"));
        p.minBond = vm.envUint("TM_MIN_BOND");
        p.rateLimit = SafeCast.toUint128(vm.envUint("VAULT_RATE_LIMIT"));
        p.trustedHeight = SafeCast.toUint64(vm.envUint("TM_TRUSTED_HEIGHT"));
        p.trusted = ITendermintLightClient.ConsensusState({
            appHash: vm.envBytes32("TM_TRUSTED_APP_HASH"),
            validatorsHash: vm.envBytes32("TM_TRUSTED_VALIDATORS_HASH"),
            nextValidatorsHash: vm.envBytes32("TM_TRUSTED_NEXT_VALIDATORS_HASH"),
            timestampNs: SafeCast.toUint64(vm.envUint("TM_TRUSTED_TIMESTAMP_NS"))
        });
    }

    function run() external {
        Params memory p = params();
        bytes32 local = keccak256(abi.encodePacked("eip155:", vm.toString(block.chainid)));
        bytes32 remote = keccak256(abi.encodePacked("cosmos:", p.neutronChainId));

        // A key in the environment never appears in the process list; without one, forge's own
        // wallet options (--private-key, --account) choose the sender.
        uint256 key = vm.envOr("SEPOLIA_DEPLOYER_PRIVATE_KEY", uint256(0));
        address owner = key == 0 ? msg.sender : vm.addr(key);
        if (key == 0) vm.startBroadcast();
        else vm.startBroadcast(key);
        TUSDC token = new TUSDC();
        TendermintLightClient lc = new TendermintLightClient(
            bytes(p.neutronChainId),
            p.trustingPeriod,
            p.maxClockDrift,
            p.challengeWindow,
            p.minBond,
            p.trustedHeight,
            p.trusted,
            owner,
            owner
        );
        TesseraOutbox outbox = new TesseraOutbox(local, owner);
        TesseraInbox inbox =
            new TesseraInbox(local, remote, p.neutronOutbox, ILightClient(address(lc)));
        BridgeVault vault =
            new BridgeVault(token, outbox, address(inbox), remote, owner, owner, p.rateLimit);
        outbox.setApp(address(vault), true);
        vm.stopBroadcast();
    }
}

// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Vm } from "forge-std/Vm.sol";
import { ITendermintLightClient as T } from "../../src/interfaces/ITendermintLightClient.sol";

/// @dev Loads light-client fixtures written by `fixturegen lc` / `lc-synthetic`.
library CometFixture {
    Vm private constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));

    struct Vote {
        uint256 flag;
        uint256 index;
        bytes sign_bytes;
        bool valid;
    }

    struct Fx {
        bytes chainId;
        uint64 trustedHeight;
        T.ConsensusState trusted;
        uint64 height;
        uint64 timeNs;
        bytes32 headerHash;
        bytes32 appHash;
        bytes submission;
        Vote[] votes;
    }

    function load(string memory name) internal view returns (Fx memory f) {
        string memory json = vm.readFile(string.concat("test/fixtures/comet/", name, ".json"));
        f.chainId = bytes(vm.parseJsonString(json, ".chain_id"));
        f.trustedHeight = uint64(vm.parseJsonUint(json, ".trusted_height"));
        f.trusted = T.ConsensusState({
            appHash: vm.parseJsonBytes32(json, ".trusted.app_hash"),
            validatorsHash: vm.parseJsonBytes32(json, ".trusted.validators_hash"),
            nextValidatorsHash: vm.parseJsonBytes32(json, ".trusted.next_validators_hash"),
            timestampNs: uint64(vm.parseJsonUint(json, ".trusted.timestamp_ns"))
        });
        f.height = uint64(vm.parseJsonUint(json, ".height"));
        f.timeNs = uint64(vm.parseJsonUint(json, ".time_ns"));
        f.headerHash = vm.parseJsonBytes32(json, ".header_hash");
        f.appHash = vm.parseJsonBytes32(json, ".app_hash");
        f.submission = vm.parseJsonBytes(json, ".submission");
        f.votes = abi.decode(
            vm.parseJsonTypeArray(
                json, ".votes", "Vote(uint256 flag,uint256 index,bytes sign_bytes,bool valid)"
            ),
            (Vote[])
        );
    }

    function sub(Fx memory f) internal pure returns (T.HeaderSubmission memory) {
        return abi.decode(f.submission, (T.HeaderSubmission));
    }
}

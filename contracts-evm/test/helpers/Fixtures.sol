// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

import { Vm } from "forge-std/Vm.sol";
import { Ics23 } from "../../src/libraries/Ics23.sol";

/// @dev Loads fixtures written by tools/fixturegen.
library Fixtures {
    Vm internal constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));

    struct WasmProofFixture {
        Ics23.WasmProof proof;
        bytes key;
        bytes value;
        bytes32 appHash;
        uint64 appHashHeight;
    }

    function wasmProof(string memory path) internal view returns (WasmProofFixture memory f) {
        string memory json = vm.readFile(path);
        f.proof.iavl = _existence(json, ".proof.iavl");
        f.proof.multistore = _existence(json, ".proof.multistore");
        f.key = vm.parseJsonBytes(json, ".iavl_key");
        f.value = vm.parseJsonBytes(json, ".value");
        f.appHash = vm.parseJsonBytes32(json, ".app_hash");
        f.appHashHeight = uint64(vm.parseJsonUint(json, ".app_hash_height"));
    }

    function _existence(string memory json, string memory at)
        private
        pure
        returns (Ics23.ExistenceProof memory ep)
    {
        ep.key = vm.parseJsonBytes(json, string.concat(at, ".key"));
        ep.value = vm.parseJsonBytes(json, string.concat(at, ".value"));
        ep.leafPrefix = vm.parseJsonBytes(json, string.concat(at, ".leaf_prefix"));
        bytes[] memory pre = vm.parseJsonBytesArray(json, string.concat(at, ".path_prefixes"));
        bytes[] memory suf = vm.parseJsonBytesArray(json, string.concat(at, ".path_suffixes"));
        ep.path = new Ics23.InnerOp[](pre.length);
        for (uint256 i = 0; i < pre.length; i++) {
            ep.path[i] = Ics23.InnerOp(pre[i], suf[i]);
        }
    }
}

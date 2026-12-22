import { readFileSync } from 'node:fs';
import path from 'node:path';
import { hexToBytes, type Hex } from 'viem';
import { describe, expect, it } from 'vitest';
import { commitmentKey, COMMITMENT_VALUE, executeCalldata, flattenWasmProof, messageId, type Message } from './ics23';

// A real devnet burn (contracts-evm/test/fixtures/e2e/neutron-burn.json) and the execute
// calldata the Go relayer builds from it (relayer/internal/tendermint/proof_test.go).
const root = path.resolve(__dirname, '../../..');
const burn = JSON.parse(readFileSync(path.join(root, 'contracts-evm/test/fixtures/e2e/neutron-burn.json'), 'utf8'));
const golden = JSON.parse(
  readFileSync(path.join(root, 'relayer/internal/tendermint/testdata/neutron-burn-execute.golden.json'), 'utf8'),
) as { height: number; calldata: Hex };

const ops = () =>
  (burn.proof_ops as { type: string; data: string }[]).map((o) => ({ type: o.type, data: hexToBytes(`0x${o.data}`) }));
const message = (): Message => {
  const m = burn.extra.message;
  return {
    version: m.version,
    srcDomain: m.src_domain,
    srcApp: m.src_app,
    nonce: BigInt(m.nonce),
    dstDomain: m.dst_domain,
    dstApp: m.dst_app,
    payload: m.payload,
  };
};
const appHash = () => hexToBytes(burn.app_hash);
const key = () => hexToBytes(burn.iavl_key);

describe('self-delivery calldata', () => {
  it('matches the Go relayer byte for byte', () => {
    const proof = flattenWasmProof(ops(), key(), COMMITMENT_VALUE, appHash());
    expect(golden.height).toBe(burn.app_hash_height);
    expect(executeCalldata(message(), BigInt(golden.height), proof)).toBe(golden.calldata);
  });

  it('rebuilds the message id and the commitment key', () => {
    expect(messageId(message())).toBe(burn.extra.id);
    const outbox = hexToBytes(`0x${burn.iavl_key.slice(4, 68)}`);
    expect(commitmentKey(outbox, hexToBytes(burn.extra.id))).toEqual(key());
  });

  it('refuses a proof against another app hash', () => {
    const other = appHash();
    other[0] ^= 1;
    expect(() => flattenWasmProof(ops(), key(), COMMITMENT_VALUE, other)).toThrow(/app hash/);
  });

  it('refuses a proof for another key or value', () => {
    const k = key();
    k[k.length - 1] ^= 1;
    expect(() => flattenWasmProof(ops(), k, COMMITMENT_VALUE, appHash())).toThrow(/another key/);
    expect(() => flattenWasmProof(ops(), key(), Uint8Array.of(2), appHash())).toThrow(/another key/);
  });

  it('refuses a tampered proof byte', () => {
    const o = ops();
    // Flip a byte in the last inner op of the IAVL proof: the store root changes.
    o[0].data[o[0].data.length - 5] ^= 1;
    expect(() => flattenWasmProof(o, key(), COMMITMENT_VALUE, appHash())).toThrow();
  });

  it('refuses proof ops in the wrong order or number', () => {
    const [a, b] = ops();
    expect(() => flattenWasmProof([b, a], key(), COMMITMENT_VALUE, appHash())).toThrow(/expected proof op/);
    expect(() => flattenWasmProof([a], key(), COMMITMENT_VALUE, appHash())).toThrow(/expected proof ops/);
  });
});

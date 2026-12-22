import 'server-only';
import { createHash } from 'node:crypto';
import { CommitmentProof, HashOp, LengthOp, type ExistenceProof } from 'cosmjs-types/cosmos/ics23/v1/proofs';
import { encodeAbiParameters, encodeFunctionData, keccak256, toHex, type Hex } from 'viem';
import { TesseraInboxAbi } from '@/lib/abi/TesseraInbox';

// The execute call a visitor signs to deliver a Neutron → Sepolia message themselves.
// A TypeScript port of relayer/internal/tendermint/proof.go: the two ICS23 proofs from an
// abci_query on /store/wasm/key are checked against the light client's app hash, then
// flattened into Ics23.sol's form. Its test matches the Go output byte for byte. The Inbox
// recomputes every hash on-chain; checking here only refuses a bad proof before a wallet sees it.

/** Message as TesseraInbox takes it (SPEC §4.3). */
export type Message = {
  version: number;
  srcDomain: Hex;
  srcApp: Hex;
  nonce: bigint;
  dstDomain: Hex;
  dstApp: Hex;
  payload: Hex;
};

export type FlatExistenceProof = { key: Hex; value: Hex; leafPrefix: Hex; path: { prefix: Hex; suffix: Hex }[] };
export type WasmProof = { iavl: FlatExistenceProof; multistore: FlatExistenceProof };
export type ProofOp = { type: string; data: Uint8Array };

/** The outbox stores 0x01 under a sent message's commitment key. */
export const COMMITMENT_VALUE = Uint8Array.of(1);

/** 0x03 ‖ outbox contract address (32 bytes) ‖ 0x01 ‖ message id (SPEC §5.2). */
export function commitmentKey(outbox: Uint8Array, id: Uint8Array): Uint8Array {
  if (outbox.length !== 32 || id.length !== 32) throw new Error('outbox and id must be 32 bytes');
  return Uint8Array.from([0x03, ...outbox, 0x01, ...id]);
}

/** keccak256(abi.encode(version, srcDomain, srcApp, nonce, dstDomain, dstApp, keccak256(payload))). */
export function messageId(m: Message): Hex {
  return keccak256(
    encodeAbiParameters(
      [
        { type: 'uint8' },
        { type: 'bytes32' },
        { type: 'bytes32' },
        { type: 'uint64' },
        { type: 'bytes32' },
        { type: 'bytes32' },
        { type: 'bytes32' },
      ],
      [m.version, m.srcDomain, m.srcApp, m.nonce, m.dstDomain, m.dstApp, keccak256(m.payload)],
    ),
  );
}

const sha256 = (...parts: Uint8Array[]) => {
  const h = createHash('sha256');
  for (const p of parts) h.update(p);
  return new Uint8Array(h.digest());
};

function varint(n: number): Uint8Array {
  const out: number[] = [];
  while (n > 0x7f) {
    out.push((n & 0x7f) | 0x80);
    n >>>= 7;
  }
  out.push(n);
  return Uint8Array.from(out);
}

const equal = (a: Uint8Array, b: Uint8Array) => a.length === b.length && a.every((x, i) => x === b[i]);

// The leaf and inner hashing both Neutron stores use (ics23 IavlSpec and TendermintSpec):
// leaf = sha256(prefix ‖ varint(len k) ‖ k ‖ varint(32) ‖ sha256(v)); inner = sha256(prefix ‖ child ‖ suffix).
const LEAF_PREFIX = { iavl: 0x00, multistore: 0x00 } as const;

function checkedRoot(ep: ExistenceProof, layer: keyof typeof LEAF_PREFIX): Uint8Array {
  const l = ep.leaf;
  if (
    !l ||
    l.hash !== HashOp.SHA256 ||
    l.prehashKey !== HashOp.NO_HASH ||
    l.prehashValue !== HashOp.SHA256 ||
    l.length !== LengthOp.VAR_PROTO ||
    l.prefix.length === 0 ||
    l.prefix[0] !== LEAF_PREFIX[layer]
  ) {
    throw new Error(`${layer}: leaf op does not match the spec`);
  }
  if (ep.key.length === 0 || ep.value.length === 0) throw new Error(`${layer}: empty key or value`);
  const hv = sha256(ep.value);
  let node = sha256(l.prefix, varint(ep.key.length), ep.key, varint(hv.length), hv);
  for (const op of ep.path) {
    if (op.hash !== HashOp.SHA256) throw new Error(`${layer}: inner hash op does not match the spec`);
    node = sha256(op.prefix, node, op.suffix);
  }
  return node;
}

function existence(op: ProofOp, type: string): ExistenceProof {
  if (op.type !== type) throw new Error(`expected proof op ${type}, got ${op.type}`);
  const exist = CommitmentProof.decode(op.data).exist;
  if (!exist) throw new Error(`${type}: not an existence proof`);
  return exist;
}

const flat = (ep: ExistenceProof): FlatExistenceProof => ({
  key: toHex(ep.key),
  value: toHex(ep.value),
  leafPrefix: toHex(ep.leaf!.prefix),
  path: ep.path.map((p) => ({ prefix: toHex(p.prefix), suffix: toHex(p.suffix) })),
});

/**
 * Checks the proof ops of an abci_query on /store/wasm/key (IAVL store proof, then the
 * multistore proof of the "wasm" store root against appHash) and returns them flattened.
 */
export function flattenWasmProof(ops: ProofOp[], key: Uint8Array, value: Uint8Array, appHash: Uint8Array): WasmProof {
  if (ops.length !== 2) throw new Error('expected proof ops ics23:iavl, ics23:simple');
  const iavl = existence(ops[0], 'ics23:iavl');
  const ms = existence(ops[1], 'ics23:simple');
  if (!equal(iavl.key, key) || !equal(iavl.value, value)) throw new Error('iavl proof is for another key or value');
  const storeRoot = checkedRoot(iavl, 'iavl');
  if (!equal(ms.key, new TextEncoder().encode('wasm')) || !equal(ms.value, storeRoot)) {
    throw new Error('multistore proof is not for the wasm store root');
  }
  if (!equal(checkedRoot(ms, 'multistore'), appHash)) throw new Error('multistore proof does not reach the app hash');
  return { iavl: flat(iavl), multistore: flat(ms) };
}

/** TesseraInbox.execute(message, height, proof) calldata. */
export function executeCalldata(m: Message, height: bigint, proof: WasmProof): Hex {
  return encodeFunctionData({ abi: TesseraInboxAbi, functionName: 'execute', args: [m, height, proof] });
}

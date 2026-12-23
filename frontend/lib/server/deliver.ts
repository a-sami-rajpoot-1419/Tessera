import 'server-only';
import { hexToBytes, type Hex } from 'viem';
import { TendermintLightClientAbi } from '@/lib/abi/TendermintLightClient';
import { TesseraInboxAbi } from '@/lib/abi/TesseraInbox';
import { query } from './db';
import { deployment } from './deployment';
import { ApiError } from './errors';
import { commitmentKey, COMMITMENT_VALUE, executeCalldata, flattenWasmProof, messageId, type Message } from './ics23';
import { log } from './log';
import { neutronBytes } from './manifest';
import { abciQuery } from './neutron';
import { chainRead, sepolia } from './sepolia';

// "Deliver it yourself": the TesseraInbox.execute call for one Neutron → Sepolia transfer,
// built the way the relayer's executor builds it (relayer/internal/roles/executor.go). The
// outbox commitment is proven at height h-1 against the app hash in the light client's
// newest finalized header h. The visitor's wallet simulates the call before they sign.
// Sepolia → Neutron needs a sync-committee update relayed from a beacon node, which a
// browser cannot produce; that direction stays with the relayers.

const MESSAGE_ID = /^0x[0-9a-f]{64}$/;

type Row = {
  id: string;
  src_chain: string;
  src_app: Hex;
  dst_app: Hex;
  nonce: string;
  payload: Hex;
  sent_block: string;
  stage: 'sent' | 'provable' | 'executed';
};

export type Delivery =
  | { status: 'ready'; chainId: number; to: Hex; data: Hex; height: number }
  | { status: 'waiting'; needsHeight: number; finalizedHeight: number }
  | { status: 'executed' }
  | { status: 'frozen' }
  | { status: 'relayer-only'; reason: string };

export async function deliveryFor(rawId: string): Promise<Delivery> {
  const id = rawId.toLowerCase();
  if (!MESSAGE_ID.test(id)) throw new ApiError('BAD_REQUEST', 'A transfer ID is 32 bytes of hex.');
  const [m] = await query<Row>(
    (db) => db`select id, src_chain, src_app, dst_app, nonce, payload, sent_block, stage from public.messages where id = ${id}`,
  );
  if (!m) throw new ApiError('NOT_FOUND', 'No transfer with this ID has been indexed yet.');
  if (m.src_chain !== 'neutron') {
    return {
      status: 'relayer-only',
      reason:
        'Delivering in this direction needs an Ethereum sync-committee update from a beacon node, which a browser cannot produce. Relayers deliver this direction.',
    };
  }
  if (m.stage === 'executed') return { status: 'executed' };

  const dep = await deployment();
  const client = sepolia(dep);
  const inbox = { address: dep.sepolia.contracts.inbox, abi: TesseraInboxAbi } as const;
  const lc = { address: dep.sepolia.contracts.tendermint_light_client, abi: TendermintLightClientAbi } as const;
  const [executed, frozen, latest] = await chainRead('delivery state', () =>
    Promise.all([
      client.readContract({ ...inbox, functionName: 'executed', args: [id as Hex] }),
      client.readContract({ ...lc, functionName: 'frozen' }),
      client.readContract({ ...lc, functionName: 'latestHeight' }),
    ]),
  );
  if (executed) return { status: 'executed' };
  if (frozen) return { status: 'frozen' };
  const h = Number(latest);
  const needs = Number(m.sent_block) + 1;
  if (h < needs) return { status: 'waiting', needsHeight: needs, finalizedHeight: h };

  const msg: Message = {
    version: 1,
    srcDomain: dep.neutron.domain as Hex,
    srcApp: m.src_app,
    nonce: BigInt(m.nonce),
    dstDomain: dep.sepolia.domain as Hex,
    dstApp: m.dst_app,
    payload: m.payload,
  };
  if (messageId(msg) !== id) {
    log.error('indexed message does not hash to its id', new Error('message id mismatch'), { id });
    throw new ApiError('INTERNAL', 'The indexed transfer does not match its ID.');
  }

  const cs = await chainRead('consensus state', () =>
    client.readContract({ ...lc, functionName: 'consensusState', args: [BigInt(h)] }),
  );
  const key = commitmentKey(neutronBytes(dep.neutron.contracts.outbox, dep.neutron.chain.bech32_prefix), hexToBytes(id as Hex));
  const res = await abciQuery('/store/wasm/key', key, { height: h - 1, prove: true });
  if (res.code !== 0 || res.height !== h - 1 || res.value.length !== 1 || res.value[0] !== COMMITMENT_VALUE[0]) {
    log.warn('no commitment proof from neutron', { id, height: h - 1, code: res.code, nodeLog: res.log.slice(0, 200) });
    throw new ApiError('CHAIN_UNAVAILABLE', `The ${dep.neutron.chain.name} node did not return a proof at height ${h - 1}.`, 30);
  }
  let data: Hex;
  try {
    const proof = flattenWasmProof(res.proofOps, key, COMMITMENT_VALUE, hexToBytes(cs.appHash));
    data = executeCalldata(msg, BigInt(h), proof);
  } catch (err) {
    log.error('commitment proof does not verify', err, { id, height: h });
    throw new ApiError('INTERNAL', `The proof from ${dep.neutron.chain.name} does not match the light client.`);
  }
  return { status: 'ready', chainId: dep.sepolia.chain_id, to: inbox.address, data, height: h };
}

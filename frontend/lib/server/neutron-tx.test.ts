import { readFileSync } from 'node:fs';
import path from 'node:path';
import { toBech32 } from '@cosmjs/encoding';
import { TxBody, TxRaw } from 'cosmjs-types/cosmos/tx/v1beta1/tx';
import { MsgExecuteContract } from 'cosmjs-types/cosmwasm/wasm/v1/tx';
import { describe, expect, it } from 'vitest';
import { authInfo, burnBody, SIMULATION_GAS, txBase64, type BurnParams } from '@/lib/client/neutron-burn';
import { ApiError } from './errors';
import { GAS_ADJUSTMENT, GAS_PRICE, MAX_GAS, parseBurnTx } from './neutron-tx';
import { limitClass } from './ratelimit';

const mint = toBech32('neutron', new Uint8Array(32).fill(3));
const denom = `factory/${mint}/tusdc`;
const params: BurnParams = {
  sender: toBech32('neutron', new Uint8Array(20).fill(1)),
  bridgeMint: mint,
  denom,
  amount: 200_000_000n,
  fee: 2_000_000n,
  recipient: '0x6348b531A3f27552039d1D40dcC657669aAB7da8',
};
const pub = new Uint8Array(33).fill(2);
const fee = { gasLimit: SIMULATION_GAS, amount: { denom: 'untrn', amount: '0' } };
const tx = (p: Partial<BurnParams> = {}, body?: Uint8Array) =>
  txBase64(body ?? burnBody({ ...params, ...p }), authInfo(pub, 4n, fee), new Uint8Array(64));

const reason = (f: () => unknown) => {
  try {
    f();
  } catch (e) {
    expect(e).toBeInstanceOf(ApiError);
    return (e as ApiError).message;
  }
  throw new Error('expected a refusal');
};

describe('parseBurnTx', () => {
  it('accepts the burn the browser builds', () => {
    const b = parseBurnTx(tx(), mint, denom);
    expect(b).toMatchObject({ sender: params.sender, amount: 200_000_000n, fee: 2_000_000n, gasLimit: SIMULATION_GAS });
    expect(b.recipient).toBe(params.recipient.toLowerCase());
  });

  it('refuses another contract, denom or fee above the cap', () => {
    expect(reason(() => parseBurnTx(tx({ bridgeMint: toBech32('neutron', new Uint8Array(32)) }), mint, denom))).toMatch(
      /another contract/,
    );
    expect(reason(() => parseBurnTx(tx({ denom: 'untrn' }), mint, denom))).toMatch(/exactly one non-zero coin/);
    expect(reason(() => parseBurnTx(tx({ fee: 2_000_001n }), mint, denom))).toMatch(/fee is above/);
  });

  it('refuses any other contract message', () => {
    const exec = (msg: unknown) =>
      TxBody.encode(
        TxBody.fromPartial({
          messages: [
            {
              typeUrl: '/cosmwasm.wasm.v1.MsgExecuteContract',
              value: MsgExecuteContract.encode(
                MsgExecuteContract.fromPartial({
                  sender: params.sender,
                  contract: mint,
                  msg: new TextEncoder().encode(JSON.stringify(msg)),
                  funds: [{ denom, amount: '100' }],
                }),
              ).finish(),
            },
          ],
        }),
      ).finish();
    for (const m of [
      { pause: {} },
      { burn: { recipient: 'ab'.repeat(20), fee: '0' }, pause: {} },
      { burn: { recipient: 'ab'.repeat(20), fee: '0', extra: 1 } },
      { burn: { recipient: 'ab'.repeat(32), fee: '0' } },
      { burn: { recipient: 'ab'.repeat(20), fee: 0 } },
    ]) {
      expect(reason(() => parseBurnTx(tx({}, exec(m)), mint, denom))).toMatch(/must be \{"burn"/);
    }
  });

  it('refuses two messages, garbage and oversized input', () => {
    const one = TxBody.decode(burnBody(params));
    const two = TxBody.encode({ ...one, messages: [one.messages[0], one.messages[0]] }).finish();
    expect(reason(() => parseBurnTx(tx({}, two), mint, denom))).toMatch(/one contract call/);
    expect(reason(() => parseBurnTx('not base64!', mint, denom))).toMatch(/base64/);
    expect(reason(() => parseBurnTx('A'.repeat(8000), mint, denom))).toMatch(/at most 4096/);
    expect(reason(() => parseBurnTx(btoa('\u0001\u0002\u0003'), mint, denom))).toMatch(/does not decode|signature/);
  });

  it('refuses a gas limit above the bound and a missing signature', () => {
    const big = txBase64(burnBody(params), authInfo(pub, 0n, { ...fee, gasLimit: MAX_GAS + 1n }), new Uint8Array(64));
    expect(reason(() => parseBurnTx(big, mint, denom))).toMatch(/gas limit/);
    const raw = TxRaw.decode(Uint8Array.from(atob(tx()), (c) => c.charCodeAt(0)));
    const unsigned = btoa(String.fromCharCode(...TxRaw.encode({ ...raw, signatures: [] }).finish()));
    expect(reason(() => parseBurnTx(unsigned, mint, denom))).toMatch(/one signature/);
  });
});

describe('gas policy', () => {
  it('matches the relayer’s', () => {
    const go = readFileSync(path.resolve(__dirname, '../../../relayer/internal/cosmwasm/client.go'), 'utf8');
    const price = go.match(/gasPriceNum, gasPriceDen = (\d+), (\d+)/);
    const adjust = go.match(/gasAdjustNum, gasAdjustDen = (\d+), (\d+)/);
    const max = go.match(/maxGas = ([\d_]+)/);
    expect([price?.[1], price?.[2]]).toEqual([String(GAS_PRICE.numerator), String(GAS_PRICE.denominator)]);
    expect([adjust?.[1], adjust?.[2]]).toEqual([String(GAS_ADJUSTMENT.numerator), String(GAS_ADJUSTMENT.denominator)]);
    expect(max?.[1].replaceAll('_', '')).toBe(String(MAX_GAS));
  });
});

describe('limitClass', () => {
  it('gives writes and proofs their own limits', () => {
    expect(limitClass('POST', '/api/v1/network/reports')).toBe('report');
    expect(limitClass('POST', '/api/v1/tusdc/neutron/broadcast')).toBe('tx');
    expect(limitClass('POST', '/api/v1/tusdc/neutron/simulate')).toBe('tx');
    expect(limitClass('GET', `/api/v1/tusdc/transfers/0x${'a'.repeat(64)}/delivery`)).toBe('proof');
    expect(limitClass('GET', '/api/v1/tusdc/neutron/accounts/neutron1x')).toBe('read');
    expect(limitClass('GET', '/api/v1/tusdc/transfers/0x1/delivery/extra')).toBe('read');
  });
});

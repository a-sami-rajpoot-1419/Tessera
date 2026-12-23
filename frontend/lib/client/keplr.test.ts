import { describe, expect, it } from 'vitest';
import type { PublicConfig } from './config';
import { keplrChainInfo } from './keplr';

const chain: PublicConfig['neutron'] = {
  chainId: 'dorado-1',
  name: 'Fetch.ai',
  prefix: 'fetch',
  feeDenom: 'atestfet',
  feeSymbol: 'TESTFET',
  feeDecimals: 18,
  gasPrice: 1_000_000_000,
  rpc: 'https://rpc.example',
  rest: 'https://rest.example',
  explorerTx: null,
  contracts: { bridgeMint: 'fetch1x' },
};

describe('keplrChainInfo', () => {
  it('describes the chain with its own prefix and fee token', () => {
    const info = keplrChainInfo(chain);
    expect(info).toMatchObject({
      chainId: 'dorado-1',
      chainName: 'Fetch.ai',
      rpc: 'https://rpc.example',
      rest: 'https://rest.example',
      bip44: { coinType: 118 },
      stakeCurrency: { coinDenom: 'TESTFET', coinMinimalDenom: 'atestfet', coinDecimals: 18 },
    });
    expect(info?.bech32Config).toEqual({
      bech32PrefixAccAddr: 'fetch',
      bech32PrefixAccPub: 'fetchpub',
      bech32PrefixValAddr: 'fetchvaloper',
      bech32PrefixValPub: 'fetchvaloperpub',
      bech32PrefixConsAddr: 'fetchvalcons',
      bech32PrefixConsPub: 'fetchvalconspub',
    });
    expect(info?.feeCurrencies[0].gasPriceStep.low).toBe(1_000_000_000);
  });

  it('suggests nothing without public endpoints, as on the devnet', () => {
    expect(keplrChainInfo({ ...chain, rpc: null, rest: null })).toBeNull();
  });
});

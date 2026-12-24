import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import testnet from '../../data/deployment.json';
import { neutronTxUrl, sepoliaTxUrl, type PublicConfig } from './config';

const cfg = {
  sepolia: { explorer: 'https://sepolia.etherscan.io' },
  neutron: { explorerTx: testnet.neutron.chain.explorer_tx },
} as PublicConfig;

describe('transaction links', () => {
  it('open each chain\'s explorer, in the form of hash it expects', () => {
    expect(sepoliaTxUrl(cfg, '0xab12')).toBe('https://sepolia.etherscan.io/tx/0xab12');
    for (const hash of ['0xab12', 'ab12', 'AB12']) {
      expect(neutronTxUrl(cfg, hash)).toBe('https://companion.fetch.ai/dorado-1/transactions/AB12');
    }
  });

  it('are absent on a devnet, which has no explorer', () => {
    const devnet = { sepolia: { explorer: null }, neutron: { explorerTx: null } } as PublicConfig;
    expect(sepoliaTxUrl(devnet, '0xab12')).toBeNull();
    expect(neutronTxUrl(devnet, 'AB12')).toBeNull();
  });

  it('are given to every transaction hash the pages show', () => {
    const sources = ['app', 'components'].flatMap((dir) =>
      readdirSync(dir, { recursive: true, encoding: 'utf8' })
        .filter((f) => f.endsWith('.tsx'))
        .map((f) => join(dir, f)),
    );
    const shown = sources.flatMap((f) =>
      [...readFileSync(f, 'utf8').matchAll(/<Hash value=\{([^}]*(?:[tT]x|hash))\}([^>]*)>/g)].map((m) => ({ f, value: m[1], rest: m[2] })),
    );
    expect(shown.length).toBeGreaterThan(10);
    for (const { f, value, rest } of shown) expect(rest, `${f}: ${value}`).toMatch(/href=/);
  });
});

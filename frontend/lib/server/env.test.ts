import { describe, expect, it } from 'vitest';
import { ConfigError, parseServerEnv } from './env';

const secret = 'x'.repeat(32);
const testnet = {
  TESSERA_ENV: 'testnet',
  TESSERA_NETWORK: 'testnet',
  TESSERA_DEPLOYMENTS_DIR: '/srv/deployments',
  TESSERA_SITE_URL: 'https://bridge.example',
  SEPOLIA_RPC_URLS: 'https://eth-sepolia.example/v2/sEcReTkEy, https://sepolia.backup.example',
  NEUTRON_RPC_URLS: 'https://rpc.neutron.example',
  TESSERA_WEB_DATABASE_URL: 'postgres://tessera_web.ref:pA55w0rd@pooler.example:6543/postgres?sslmode=require',
  TESSERA_RATE_LIMIT_SECRET: secret,
  TESSERA_CLIENT_IP_HEADER: 'x-real-ip',
  TESSERA_NETWORK_HOST: 'network.tessera.example',
};

function problems(over: Record<string, string | undefined>): string[] {
  try {
    parseServerEnv({ ...testnet, ...over });
  } catch (e) {
    expect(e).toBeInstanceOf(ConfigError);
    return (e as ConfigError).problems;
  }
  return [];
}

describe('parseServerEnv', () => {
  it('accepts a complete testnet configuration', () => {
    const e = parseServerEnv(testnet);
    expect(e.sepoliaRpcUrls).toHaveLength(2);
    expect(e.hosts.network).toBe('network.tessera.example');
    expect(e.hosts.tusdc).toBeUndefined();
  });

  it('names every missing value', () => {
    const p = problems({ TESSERA_WEB_DATABASE_URL: undefined, TESSERA_RATE_LIMIT_SECRET: '' });
    expect(p.join('\n')).toMatch(/TESSERA_WEB_DATABASE_URL/);
    expect(p.join('\n')).toMatch(/TESSERA_RATE_LIMIT_SECRET/);
  });

  it('refuses local, plain-HTTP and unencrypted endpoints outside devnet, without echoing them', () => {
    const p = problems({
      SEPOLIA_RPC_URLS: 'http://eth-sepolia.example/v2/sEcReTkEy',
      NEUTRON_RPC_URLS: 'https://localhost:26657',
      TESSERA_WEB_DATABASE_URL: 'postgres://u:pA55w0rd@db.example:5432/postgres',
    }).join('\n');
    expect(p).toMatch(/SEPOLIA_RPC_URLS\[0\]: a testnet deployment must use https/);
    expect(p).toMatch(/NEUTRON_RPC_URLS\[0\]: a testnet deployment must not use a local endpoint/);
    expect(p).toMatch(/sslmode=require/);
    expect(p).not.toMatch(/sEcReTkEy|pA55w0rd/);
  });

  it('takes Turnstile keys together, and real ones outside devnet', () => {
    expect(parseServerEnv(testnet).turnstile).toBeNull();
    const real = { TESSERA_TURNSTILE_SITE_KEY: '0x4AAAAAAAsite', TESSERA_TURNSTILE_SECRET: '0x4AAAAAAAsEcReT' };
    expect(parseServerEnv({ ...testnet, ...real }).turnstile).toEqual({ siteKey: '0x4AAAAAAAsite', secret: '0x4AAAAAAAsEcReT' });
    const half = problems({ TESSERA_TURNSTILE_SECRET: real.TESSERA_TURNSTILE_SECRET }).join();
    expect(half).toMatch(/set both, or neither/);
    expect(half).not.toMatch(/sEcReT/);
    const test = { TESSERA_TURNSTILE_SITE_KEY: '1x00000000000000000000AA', TESSERA_TURNSTILE_SECRET: `1x${'0'.repeat(31)}AA` };
    expect(problems(test).join()).toMatch(/test keys/);
    expect(problems({ ...test, TESSERA_ENV: 'devnet' })).toEqual([]);
  });

  it('lets a devnet use local endpoints', () => {
    const e = parseServerEnv({
      ...testnet,
      TESSERA_ENV: 'devnet',
      SEPOLIA_RPC_URLS: 'http://127.0.0.1:8545',
      NEUTRON_RPC_URLS: 'http://localhost:26657',
      TESSERA_WEB_DATABASE_URL: 'postgres://tessera_web@127.0.0.1:55432/tessera',
      TESSERA_CLIENT_IP_HEADER: 'none',
    });
    expect(e.env).toBe('devnet');
  });

  it('takes the site address from TESSERA_SITE_URL, else from Vercel, and requires one on a testnet', () => {
    expect(parseServerEnv({ ...testnet, TESSERA_SITE_URL: 'https://bridge.example/' }).siteUrl).toBe('https://bridge.example');
    const vercel = { ...testnet, TESSERA_SITE_URL: undefined, VERCEL_PROJECT_PRODUCTION_URL: 'tessera.vercel.app' };
    expect(parseServerEnv(vercel).siteUrl).toBe('https://tessera.vercel.app');
    expect(problems({ TESSERA_SITE_URL: undefined }).join()).toMatch(/TESSERA_SITE_URL/);
    for (const bad of ['http://bridge.example', 'https://localhost', 'https://bridge.example/app', 'https://bridge.example?a=1', 'bridge.example']) {
      expect(problems({ TESSERA_SITE_URL: bad }), bad).toHaveLength(1);
    }
  });

  it('requires a trusted client-address header on a testnet', () => {
    expect(problems({ TESSERA_CLIENT_IP_HEADER: 'none' }).join()).toMatch(/TESSERA_CLIENT_IP_HEADER/);
  });

  it('caps the endpoint list', () => {
    const six = Array.from({ length: 6 }, (_, i) => `https://rpc${i}.example`).join(',');
    expect(problems({ SEPOLIA_RPC_URLS: six }).join()).toMatch(/1 to 5/);
  });
});

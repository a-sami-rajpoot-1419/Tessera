import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiClientError, apiGet, errorFromResponse } from './api';
import { appPath, consolePath } from './config';
import { ago, countdown, duration, eth, short, units } from './format';
import { GIVE_UP_MS, MAX_POLL_MS, MAX_RETRIES, MAX_RETRY_DELAY_MS, nextPoll, retryDelay, sameList, shouldRetry } from './live';
import { NEEDS_BEACON, NEEDS_EVM_KEY, NEEDS_NEUTRON_KEY, OPERATOR_NAME, ROLES, relayerEnv } from './onboard';

const envelope = (code: string, retryable: boolean, extra: Record<string, unknown> = {}) =>
  JSON.stringify({ error: { code, message: `msg ${code}`, retryable, ref: 'r-1', ...extra } });

describe('sameList', () => {
  const h = '/api/v1/network/headers?limit=20&offset=0';
  it('keeps rows on screen only while turning pages of the same list', () => {
    expect(sameList(h, '/api/v1/network/headers?limit=20&offset=40')).toBe(true);
    expect(sameList(h, '/api/v1/network/headers?limit=20&offset=0&status=pending')).toBe(false);
    expect(sameList('/api/v1/tusdc/transfers?account=0xa&limit=21', '/api/v1/tusdc/transfers?account=0xb&limit=21')).toBe(false);
    expect(sameList('/api/v1/tusdc/transfers?account=0xa&limit=21', '/api/v1/tusdc/transfers?account=0xa&limit=41')).toBe(true);
    expect(sameList(undefined, h)).toBe(false);
  });
});

describe('errorFromResponse', () => {
  it('keeps the server envelope: code, message, retryability, Retry-After and ref', async () => {
    const e = await errorFromResponse(new Response(envelope('RATE_LIMITED', true, { retryAfter: 7 }), { status: 429 }));
    expect(e).toMatchObject({ code: 'RATE_LIMITED', message: 'msg RATE_LIMITED', retryable: true, status: 429, retryAfter: 7, ref: 'r-1' });
  });

  it('describes a body that is not ours from its status alone', async () => {
    const proxy502 = await errorFromResponse(
      new Response('<html>bad gateway</html>', { status: 502, headers: { 'retry-after': '5', 'x-request-id': 'r-2' } }),
    );
    expect(proxy502).toMatchObject({ code: 'BAD_RESPONSE', retryable: true, retryAfter: 5, ref: 'r-2' });
    const notFound = await errorFromResponse(new Response('', { status: 404 }));
    expect(notFound).toMatchObject({ code: 'BAD_RESPONSE', retryable: false, status: 404 });
  });
});

describe('apiGet', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('reports an unreachable server as a retryable NETWORK error', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('fetch failed')));
    await expect(apiGet('/api/v1/x')).rejects.toMatchObject({ code: 'NETWORK', retryable: true });
  });

  it('passes a caller cancellation through instead of reporting a failure', async () => {
    const ctl = new AbortController();
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(() => {
        ctl.abort();
        return Promise.reject(new DOMException('aborted', 'AbortError'));
      }),
    );
    await expect(apiGet('/api/v1/x', ctl.signal)).rejects.not.toBeInstanceOf(ApiClientError);
  });

  it('returns the parsed body on success and the envelope as an error otherwise', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{"ok":1}', { status: 200 })));
    await expect(apiGet('/api/v1/x')).resolves.toEqual({ ok: 1 });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(envelope('NOT_FOUND', false), { status: 404 })));
    await expect(apiGet('/api/v1/x')).rejects.toMatchObject({ code: 'NOT_FOUND', retryable: false });
  });
});

describe('retry and polling policy', () => {
  const transient = new ApiClientError('CHAIN_UNAVAILABLE', 'x', true);
  const permanent = new ApiClientError('BAD_REQUEST', 'x', false);

  it('retries only transient failures, at most MAX_RETRIES times', () => {
    expect(shouldRetry(0, transient)).toBe(true);
    expect(shouldRetry(MAX_RETRIES - 1, transient)).toBe(true);
    expect(shouldRetry(MAX_RETRIES, transient)).toBe(false);
    expect(shouldRetry(0, permanent)).toBe(false);
    expect(shouldRetry(0, new Error('render bug'))).toBe(false);
  });

  it('honours Retry-After up to a cap, else full jitter that grows and is capped', () => {
    expect(retryDelay(0, new ApiClientError('RATE_LIMITED', 'x', true, 429, 3))).toBe(3000);
    expect(retryDelay(0, new ApiClientError('RATE_LIMITED', 'x', true, 429, 3600))).toBe(MAX_RETRY_DELAY_MS);
    expect(retryDelay(0, transient, () => 0)).toBe(0);
    expect(retryDelay(1, transient, () => 0.999)).toBeLessThan(2000);
    expect(retryDelay(10, transient, () => 0.999)).toBeLessThan(8000);
  });

  it('polls on schedule while healthy, backs off while failing, and stops after GIVE_UP_MS', () => {
    expect(nextPoll(5000, null, 0, 0)).toBe(5000);
    expect(nextPoll(5000, 0, 1, 1000)).toBe(10_000);
    expect(nextPoll(5000, 0, 3, 1000)).toBe(40_000);
    expect(nextPoll(5000, 0, 9, 1000)).toBe(MAX_POLL_MS);
    expect(nextPoll(5000, 0, 20, GIVE_UP_MS - 1)).toBe(MAX_POLL_MS);
    expect(nextPoll(5000, 0, 20, GIVE_UP_MS)).toBe(false);
  });
});

describe('format', () => {
  it('writes exact values shorter, never rounding a non-zero amount to zero', () => {
    expect(eth('1000000000000000000')).toBe('1 ETH');
    expect(eth('50000000000000000')).toBe('0.05 ETH');
    expect(eth('1234567890000000000000')).toBe('1,234.5678 ETH');
    expect(eth('1')).toBe('< 0.0001 ETH');
    expect(eth('0')).toBe('0 ETH');
    expect(units('198000000000000000000', 18)).toBe('198');
    expect(short('0x70997970C51812dc3A010C7d01b50e0d17dc79C8')).toBe('0x7099…79C8');
  });

  it('writes durations, ages and countdowns', () => {
    expect(duration(60)).toBe('1 min');
    expect(duration(90)).toBe('1 min 30 s');
    expect(duration(3600)).toBe('1 h');
    expect(duration(3 * 86_400)).toBe('3 d');
    expect(ago(0, 18_000)).toBe('18 s ago');
    expect(countdown(new Date(41_000).toISOString(), 0)).toBe('0:41');
    expect(countdown(new Date(0).toISOString(), 1)).toBeNull();
  });
});

describe('consolePath', () => {
  it('is the same page at /network/… and on the console host', () => {
    expect(consolePath('/network')).toBe('');
    expect(consolePath('/')).toBe('');
    expect(consolePath('/network/relayers/0xabc')).toBe('/relayers/0xabc');
    expect(consolePath('/relayers/0xabc')).toBe('/relayers/0xabc');
    expect(consolePath('/networks')).toBe('/networks');
    expect(appPath('tusdc', '/tusdc/transfers/0x1')).toBe('/transfers/0x1');
    expect(appPath('tusdc', '/tusdc')).toBe('');
    expect(appPath('tusdc', '/faucet/')).toBe('/faucet');
  });
});

describe('relayer.env', () => {
  // relayer/internal/config is the authority on what each role needs.
  const goConfig = readFileSync(resolve(__dirname, '../../../relayer/internal/config/config.go'), 'utf8');
  const roleNames = Object.fromEntries(
    [...goConfig.matchAll(/\t(Role\w+)\s+Role = "([a-z-]+)"/g)].map((m) => [m[1], m[2]]),
  );
  // Every `name = []Role{...}` list in config.go, by name (gofmt may align the `=`).
  const goLists = new Map(
    [...goConfig.matchAll(/(\w+)\s*=\s*\[\]Role\{([^}]*)\}/g)].map((m) => [
      m[1],
      m[2].split(',').map((r) => roleNames[r.trim()]).sort(),
    ]),
  );
  const goList = (name: string) => {
    const list = goLists.get(name);
    if (!list) throw new Error(`${name} not found in config.go`);
    return list;
  };

  it('lists the same roles and secret requirements as the relayer', () => {
    expect([...ROLES].sort()).toEqual(goList('AllRoles'));
    expect([...NEEDS_EVM_KEY].sort()).toEqual(goList('needsEVMKey'));
    expect([...NEEDS_NEUTRON_KEY].sort()).toEqual(goList('needsNeutronKey'));
    expect([...NEEDS_BEACON].sort()).toEqual(goList('needsBeacon'));
    const operator = goConfig.match(/operatorName\s*=\s*regexp\.MustCompile\(`([^`]+)`\)/);
    expect(operator?.[1]).toBe(OPERATOR_NAME.source);
  });

  it('sets every variable the relayer requires, and none it does not read', () => {
    const read = new Set([...goConfig.matchAll(/(?:req|getenv)\("([A-Z_]+)"\)/g)].map((m) => m[1]));
    const all = relayerEnv({ roles: [...ROLES], operator: 'op', env: 'testnet', network: 'testnet', reportUrl: 'https://x' });
    const written = new Set(
      all
        .split('\n')
        .filter((l) => l !== '' && !l.startsWith('#'))
        .map((l) => l.slice(0, l.indexOf('='))),
    );
    expect(read.size).toBeGreaterThan(5);
    expect([...written].sort()).toEqual([...read].sort());
  });

  it('asks for exactly the keys the chosen roles need, and fills in no secret', () => {
    const base = { operator: 'op', env: 'testnet' as const, network: 'testnet', reportUrl: 'https://network.example' };
    const watcher = relayerEnv({ ...base, roles: ['watcher'] });
    expect(watcher).toContain('RELAYER_EVM_PRIVATE_KEY=\n');
    expect(watcher).not.toContain('RELAYER_NEUTRON_MNEMONIC');
    expect(watcher).not.toContain('SEPOLIA_BEACON_URL');
    expect(watcher).not.toContain('TESSERA_MIN_FEE');
    expect(watcher).toContain('TESSERA_REPORT_URL=https://network.example\n');
    const all = relayerEnv({ ...base, roles: [...ROLES] });
    expect(all).toContain('RELAYER_NEUTRON_MNEMONIC=\n');
    expect(all).toContain('SEPOLIA_BEACON_URL=\n');
    for (const secret of ['RELAYER_EVM_PRIVATE_KEY', 'RELAYER_NEUTRON_MNEMONIC', 'TESSERA_DATABASE_URL']) {
      expect(all.split('\n')).toContain(`${secret}=`);
    }
  });
});

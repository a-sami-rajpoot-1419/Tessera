import { readFileSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { ApiError, revertMessage } from './errors';
import { classifyDbError, indexFailure } from './db';
import { RetryExhaustedError } from './retry';
import { decodeSmartResponse, encodeSmartQuery } from './neutron';
import { clientAddress, clientNetwork, limitHeaders, limitKey } from './ratelimit';
import { FEE_CAP_DIVISOR, accountHex } from './tusdc';

describe('ApiError', () => {
  it('builds the envelope the UI reads', () => {
    const e = new ApiError('RATE_LIMITED', 'Too many requests.', 12);
    expect(e.status).toBe(429);
    expect(e.body('ref-1')).toEqual({
      error: { code: 'RATE_LIMITED', message: 'Too many requests.', retryable: true, retryAfter: 12, ref: 'ref-1' },
    });
    expect(new ApiError('NOT_BONDED', 'x').retryable).toBe(false);
  });

  it('maps contract errors to plain words, with a fallback', () => {
    expect(revertMessage('AlreadyExecuted')).toMatch(/already been delivered/);
    expect(revertMessage('SomethingNew')).toBe('The contract refused the transaction.');
  });

  it('names only errors the contracts define', () => {
    const src = readFileSync(path.resolve(__dirname, '../../../relayer/internal/contracts/abi/TesseraInbox.json'), 'utf8');
    expect(src).toMatch(/"name": "AlreadyExecuted"/);
  });
});

describe('fee cap', () => {
  it('matches the Solidity constant', () => {
    const sol = readFileSync(path.resolve(__dirname, '../../../contracts-evm/src/libraries/TusdcPayload.sol'), 'utf8');
    const m = sol.match(/FEE_CAP_DIVISOR = (\d+);/);
    expect(m).not.toBeNull();
    expect(Number(m![1])).toBe(FEE_CAP_DIVISOR);
  });
});

describe('CosmWasm smart query protobuf', () => {
  it('encodes the request and decodes a response', () => {
    const req = encodeSmartQuery('neutron1abc', { supply: {} });
    const addr = Buffer.from('neutron1abc');
    const msg = Buffer.from('{"supply":{}}');
    expect(Buffer.from(req)).toEqual(Buffer.from([0x0a, addr.length, ...addr, 0x12, msg.length, ...msg]));
    const data = Buffer.from('"12345"');
    const resp = Uint8Array.from([0x0a, data.length, ...data]);
    expect(Buffer.from(decodeSmartResponse(resp)).toString()).toBe('"12345"');
  });

  it('handles multi-byte lengths and refuses truncation', () => {
    const big = Buffer.alloc(300, 0x61);
    const resp = Uint8Array.from([0x0a, 0xac, 0x02, ...big]);
    expect(decodeSmartResponse(resp)).toHaveLength(300);
    expect(() => decodeSmartResponse(resp.subarray(0, 10))).toThrow();
  });
});

describe('rate limit', () => {
  const h = (pairs: Record<string, string>) => new Headers(pairs);

  it('takes the client address only from the configured header', () => {
    expect(clientAddress(h({ 'x-real-ip': '203.0.113.7', 'x-forwarded-for': '6.6.6.6' }), { clientIpHeader: 'x-real-ip' })).toBe('203.0.113.7');
    // A client can prepend to x-forwarded-for; the proxy's own entry is the last.
    expect(clientAddress(h({ 'x-forwarded-for': '6.6.6.6, 203.0.113.7' }), { clientIpHeader: 'x-forwarded-for' })).toBe('203.0.113.7');
    expect(clientAddress(h({ 'x-real-ip': '1.1.1.1' }), { clientIpHeader: 'none' })).toBe('');
  });

  it('counts an IPv6 customer once, whichever of their addresses they use', () => {
    const via = (a: string) => clientAddress(new Headers({ 'x-real-ip': a }), { clientIpHeader: 'x-real-ip' });
    expect(via('2001:db8:1:2::1')).toBe(via('2001:0DB8:1:2:ffff:ffff:ffff:ffff'));
    expect(via('2001:db8:1:2::1')).not.toBe(via('2001:db8:1:3::1'));
    expect(clientNetwork('::1')).toBe('0:0:0:0::/64');
    expect(clientNetwork('fe80::1%eth0')).toBe('fe80:0:0:0::/64');
    // Every IPv4 client can arrive as ::ffff:a.b.c.d, and they are not one customer.
    expect(clientNetwork('::ffff:203.0.113.7')).toBe('203.0.113.7');
    expect(clientNetwork('not an address')).toBe('not an address');
  });

  it('keys by class and address without storing the address', () => {
    const a = limitKey('s'.repeat(32), 'read', '203.0.113.7');
    expect(a).toHaveLength(32);
    expect(a.equals(limitKey('s'.repeat(32), 'report', '203.0.113.7'))).toBe(false);
    expect(a.equals(limitKey('t'.repeat(32), 'read', '203.0.113.7'))).toBe(false);
    expect(a.toString('latin1')).not.toContain('203.0.113.7');
  });

  it('sets Retry-After only when refused', () => {
    const resetAt = new Date(10_000);
    expect(limitHeaders({ allowed: true, limit: 5, remaining: 2, resetAt }, 4_000)).toEqual({
      'ratelimit-limit': '5',
      'ratelimit-remaining': '2',
      'ratelimit-reset': '6',
    });
    expect(limitHeaders({ allowed: false, limit: 5, remaining: 0, resetAt }, 4_000)['retry-after']).toBe('6');
  });
});

describe('classifyDbError', () => {
  it('retries connection and pooler errors only', () => {
    expect(classifyDbError({ code: 'ECONNREFUSED' }).retry).toBe(true);
    expect(classifyDbError({ code: '08006' }).retry).toBe(true);
    expect(classifyDbError({ code: '53300' }).retry).toBe(true);
    expect(classifyDbError({ code: '42501' }).retry).toBe(false); // permission denied
    expect(classifyDbError({ code: 'TS006' }).retry).toBe(false);
    expect(classifyDbError(new Error('x')).retry).toBe(false);
  });
});

describe('indexFailure', () => {
  it('reports an unreachable or refusing index as unavailable, and a query bug as a bug', () => {
    expect(indexFailure(new RetryExhaustedError(3, new Error('x'), false))?.code).toBe('INDEX_UNAVAILABLE');
    expect(indexFailure({ code: '28000', message: 'role "tessera_web" is not permitted to log in' })?.code).toBe('INDEX_UNAVAILABLE');
    expect(indexFailure({ code: '28P01', message: 'password authentication failed' })?.code).toBe('INDEX_UNAVAILABLE');
    expect(indexFailure({ code: '42703', message: 'column does not exist' })).toBeNull();
  });
});

describe('accountHex', () => {
  it('accepts EVM and neutron addresses', () => {
    expect(accountHex('0xABCDEF0123456789abcdef0123456789ABCDEF01', 'neutron')).toBe('0xabcdef0123456789abcdef0123456789abcdef01');
    expect(accountHex('neutron1qypqxpq9qcrsszg2pvxq6rs0zqg3yyc5ma9uum', 'neutron')).toBe('0x0102030405060708090a0b0c0d0e0f1011121314');
    expect(() => accountHex("x' or 1=1", 'neutron')).toThrow(ApiError);
  });
});

describe('linkPrefixes', () => {
  it('links each app on its own host when it has one, else by path', async () => {
    const { linkPrefixes } = await import('./public-config');
    const hosts = { network: 'network.example.org', tusdc: 'tusdc.example.org' };
    expect(linkPrefixes('example.org', hosts, 'https')).toEqual({
      network: 'https://network.example.org',
      tusdc: 'https://tusdc.example.org',
      site: '',
    });
    // An app's own host has no /about or /docs, so the footer must leave for the main site.
    expect(linkPrefixes('network.example.org', hosts, 'https', 'https://example.org')).toEqual({
      network: '',
      tusdc: 'https://tusdc.example.org',
      site: 'https://example.org',
    });
    expect(linkPrefixes('127.0.0.1:3000', {}, 'http')).toEqual({ network: '/network', tusdc: '/tusdc', site: '' });
  });
});

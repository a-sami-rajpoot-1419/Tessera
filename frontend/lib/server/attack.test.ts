import { describe, expect, it, vi } from 'vitest';
import { attackRefusal, checkHuman, TURNSTILE_ACTION } from './attack';
import type { ApiError } from './errors';
import { limitClass } from './ratelimit';

const answering = (body: unknown) => vi.fn(async () => new Response(JSON.stringify(body)));
const codeOf = (p: Promise<void>) => p.then(() => 'passed', (e: ApiError) => e.code);

describe('checkHuman', () => {
  it('passes only a token solved for this action', async () => {
    const ok = answering({ success: true, action: TURNSTILE_ACTION });
    expect(await codeOf(checkHuman('t', 's', [], ok))).toBe('passed');
    const [url, init] = ok.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('https://challenges.cloudflare.com/turnstile/v0/siteverify');
    expect(JSON.parse(String(init.body))).toEqual({ secret: 's', response: 't' });
    expect(await codeOf(checkHuman('t', 's', [], answering({ success: true, action: 'login' })))).toBe('NOT_HUMAN');
    expect(await codeOf(checkHuman('t', 's', [], answering({ success: false, 'error-codes': ['timeout-or-duplicate'] })))).toBe('NOT_HUMAN');
  });

  it('refuses a token solved on another site, and takes Cloudflare’s test keys', async () => {
    const hosts = ['bridge.example', 'network.bridge.example'];
    const from = (hostname?: string) => answering({ success: true, action: TURNSTILE_ACTION, hostname });
    expect(await codeOf(checkHuman('t', 's', hosts, from('network.bridge.example')))).toBe('passed');
    expect(await codeOf(checkHuman('t', 's', hosts, from('evil.example')))).toBe('NOT_HUMAN');
    expect(await codeOf(checkHuman('t', 's', hosts, from(undefined)))).toBe('NOT_HUMAN');
    expect(await codeOf(checkHuman('t', 's', hosts, answering({ success: true, hostname: 'example.com' })))).toBe('passed');
  });

  it('never lets a visitor through when Cloudflare fails or refuses the secret', async () => {
    expect(await codeOf(checkHuman('t', 's', [], answering({ success: false, 'error-codes': ['invalid-input-secret'] })))).toBe('DEMO_UNAVAILABLE');
    expect(await codeOf(checkHuman('t', 's', [], answering({ nonsense: 1 })))).toBe('UPSTREAM_TIMEOUT');
    expect(await codeOf(checkHuman('t', 's', [], vi.fn(async () => Promise.reject(new Error('down')))))).toBe('UPSTREAM_TIMEOUT');
  });
});

describe('attackRefusal', () => {
  it('explains each refusal and accepts nothing it does not know', () => {
    expect(attackRefusal('queued', null)).toBeNull();
    const cooling = attackRefusal('cooldown', new Date(61_500), 1_000);
    expect(cooling?.code).toBe('RATE_LIMITED');
    expect(cooling?.retryAfter).toBe(61);
    expect(attackRefusal('offline', null)?.code).toBe('DEMO_UNAVAILABLE');
    expect(attackRefusal('unfunded', null)?.code).toBe('DEMO_UNAVAILABLE');
    expect(() => attackRefusal('surprise', null)).toThrow(/unknown/);
  });
});

it('limits attack requests apart from reads', () => {
  expect(limitClass('POST', '/api/v1/network/attack')).toBe('attack');
  expect(limitClass('GET', '/api/v1/network/attack')).toBe('read');
});

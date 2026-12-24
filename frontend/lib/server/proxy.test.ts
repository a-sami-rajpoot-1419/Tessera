import { unstable_doesMiddlewareMatch as doesProxyMatch } from 'next/experimental/testing/server';
import { describe, expect, it } from 'vitest';
import { config } from '@/proxy';

const runsFor = (url: string, headers: Record<string, string> = {}) => doesProxyMatch({ config, nextConfig: {}, url, headers });

describe('proxy', () => {
  // The rate limit and the security headers are applied there.
  it('runs for every page and API request, whatever headers the client sends', () => {
    for (const url of ['/', '/about', '/network/relayers', '/api/v1/health', '/api/v1/tusdc/transfers']) {
      expect(runsFor(url), url).toBe(true);
      expect(runsFor(url, { purpose: 'prefetch' }), url).toBe(true);
      expect(runsFor(url, { 'next-router-prefetch': '1' }), url).toBe(true);
    }
  });

  it('leaves static files alone', () => {
    expect(runsFor('/_next/static/chunks/main.js')).toBe(false);
    expect(runsFor('/favicon.ico')).toBe(false);
  });
});

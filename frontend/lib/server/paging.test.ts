import { describe, expect, it } from 'vitest';
import { MAX_OFFSET, offsetParam, pageWindow } from './paging';

const url = (q: string) => new URL(`https://x.test/api${q}`);

describe('offsetParam', () => {
  it('defaults to the first page and accepts whole numbers', () => {
    expect(offsetParam(url(''))).toBe(0);
    expect(offsetParam(url('?offset=40'))).toBe(40);
  });
  it.each(['-1', '1.5', 'x', '', String(MAX_OFFSET + 1)])('refuses %j', (v) => {
    expect(() => offsetParam(url(`?offset=${v}`))).toThrow(/offset must be/);
  });
});

describe('pageWindow', () => {
  const desc = (a: number, b: number) => b - a;
  // Fresh rows newest, interleaved with the index, and all older than some of it.
  it.each([[[]], [[100, 99]], [[100, 41.5, 20.5]], [[3.5, 2.5, 1.5]]])('walks every row once with fresh rows %j', (fresh: number[]) => {
    const index = Array.from({ length: 47 }, (_, i) => 47 - i);
    const all = [...fresh, ...index].sort(desc);
    for (const limit of [1, 5, 20]) {
      const seen: number[] = [];
      for (let offset = 0, more = true; more; offset += limit) {
        const w = pageWindow({ limit, offset }, fresh.length);
        const page = w.cut([...fresh, ...index.slice(w.skip, w.skip + w.take)].sort(desc));
        seen.push(...page.items);
        more = page.hasMore;
      }
      expect(seen).toEqual(all);
    }
  });
});

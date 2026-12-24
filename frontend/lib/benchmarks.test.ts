import { describe, expect, it } from 'vitest';
import { benchmarks } from './benchmarks';

// The /benchmark page shows only this summary, so each part of it must say which raw file
// in benchmarks/data it came from and the full commit it was measured at.
const COMMIT = /^[0-9a-f]{40}$/;
const RAW = /^benchmarks\/data\/\d{4}-\d{2}-\d{2}\/[\w.-]+$/;

describe('benchmark summary', () => {
  it('names the raw file and commit of every gas section', () => {
    for (const part of [benchmarks.gas.sepolia, benchmarks.gas.neutron]) {
      expect(part.source).toMatch(RAW);
      expect(part.provenance.commit).toMatch(COMMIT);
    }
  });

  it('names the raw file and commit of every latency run, with its samples', () => {
    for (const run of benchmarks.latency.neutronToSepolia) {
      expect(run.source).toMatch(RAW);
      expect(run.provenance.commit).toMatch(COMMIT);
      expect(run.total.n).toBe(run.provenance.samples);
      expect(run.total.median_ci95[0]).toBeLessThanOrEqual(run.total.median);
      expect(run.total.median_ci95[1]).toBeGreaterThanOrEqual(run.total.median);
    }
  });

  it('derives the cap crossover from the measured points', () => {
    const { validators, txGasCap, fullVerifyFitsUpTo, fullVerifyExceedsFrom } = benchmarks.gas.sepolia;
    for (const v of validators) expect(v.fullVerifyFits).toBe(v.fullVerify <= txGasCap);
    expect(validators.find((v) => v.n === fullVerifyFitsUpTo)?.fullVerifyFits).toBe(true);
    expect(validators.find((v) => v.n === fullVerifyExceedsFrom)?.fullVerifyFits).toBe(false);
  });

  it('gives every published figure its source, and ours its raw file', () => {
    expect(benchmarks.published.readAt).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    expect(benchmarks.published.topics.length).toBeGreaterThan(0);
    for (const t of benchmarks.published.topics) {
      expect(t.ours.source, t.id).toMatch(RAW);
      expect(t.others.length, t.id).toBeGreaterThan(0);
      for (const o of t.others) {
        expect(o.url, t.id).toMatch(/^https:\/\//);
        expect(o.quote, t.id).toMatch(/\d/);
      }
    }
  });

  it('prices cost from a measured gas price', () => {
    if (benchmarks.cost === null) return;
    expect(benchmarks.cost.source).toMatch(RAW);
    expect(benchmarks.cost.priceWei.median).toBeGreaterThan(0);
  });
});

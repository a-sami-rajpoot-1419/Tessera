import { describe, expect, it } from 'vitest';
import { docPages } from '../docs';
import { llmsFullTxt, llmsTxt, markdown, markdownPath } from './agent-docs';
import { canonicalUrl, googleVerification, indexable } from './seo';
import { faqEntries } from './structured-data';

const site = 'https://bridge.example';
const plain = { env: 'testnet', siteUrl: site, hosts: {} } as const;

describe('canonicalUrl', () => {
  it('gives a page one address, whichever host serves it', () => {
    expect(canonicalUrl(plain, '/')).toBe(site);
    expect(canonicalUrl(plain, '/network/relayers')).toBe(`${site}/network/relayers`);
    const split = { ...plain, hosts: { network: 'network.bridge.example' } };
    expect(canonicalUrl(split, '/network/relayers')).toBe('https://network.bridge.example/relayers');
    expect(canonicalUrl(split, '/network')).toBe('https://network.bridge.example');
    expect(canonicalUrl(split, '/networking')).toBe(`${site}/networking`);
    expect(canonicalUrl(split, '/tusdc')).toBe(`${site}/tusdc`);
  });

  it('is absent without a site address, and only a testnet is indexed', () => {
    expect(canonicalUrl({ ...plain, siteUrl: null }, '/')).toBeNull();
    expect(indexable(plain)).toBe(true);
    expect(indexable({ ...plain, env: 'devnet' })).toBe(false);
  });
});

describe('googleVerification', () => {
  it('is served from the verified address only', () => {
    expect(googleVerification({ siteUrl: 'https://tessera-bridge.vercel.app' })).toMatch(/^[\w-]{43}$/);
    expect(googleVerification({ siteUrl: site })).toBeUndefined();
    expect(googleVerification({ siteUrl: null })).toBeUndefined();
  });
});

describe('files for AI agents', () => {
  it('follow the llms.txt format and list every documentation page', () => {
    const text = llmsTxt(site);
    expect(text).toMatch(/^# Tessera\n\n> \S/);
    expect(text.match(/^# /gm)).toHaveLength(1);
    for (const p of docPages) expect(text).toContain(`](${site}${markdownPath(p.slug)}): ${p.description}`);
  });

  it('carry every page in full, with no link that only works on the site', () => {
    const full = llmsFullTxt(site);
    for (const p of docPages) {
      expect(full).toContain(markdown(p, site));
      expect(markdown(p, site), p.slug).not.toMatch(/\]\(\//);
    }
  });
});

describe('FAQ structured data', () => {
  it('holds every question of the page with a plain-text answer', () => {
    const body = docPages.find((p) => p.slug === 'faq')!.body;
    const entries = faqEntries(body);
    expect(entries).toHaveLength(body.match(/^## /gm)!.length);
    for (const { question, answer } of entries) {
      expect(question).toMatch(/\?$/);
      expect(answer, question).toMatch(/^[A-Z].*\.$/);
      expect(answer, question).not.toMatch(/\]\(|<!--/);
    }
  });
});

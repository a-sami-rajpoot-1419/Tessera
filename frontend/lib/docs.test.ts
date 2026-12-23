import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { DocMarkdown } from '@/app/(site)/docs/_components/DocMarkdown';
import { docHref } from './client/doc-links';
import { docPages } from './docs';

const html = new Map(docPages.map((p) => [docHref(p.slug), renderToStaticMarkup(createElement(DocMarkdown, { body: p.body }))]));
const text = (h: string) => h.replace(/<pre[\s\S]*?<\/pre>|<code[\s\S]*?<\/code>/g, '').replace(/<[^>]+>/g, '');

describe('documentation pages', () => {
  it('have unique slugs and one top heading each', () => {
    expect(new Set(docPages.map((p) => p.slug)).size).toBe(docPages.length);
    for (const [url, h] of html) expect(h.match(/<h1/g), url).toHaveLength(1);
  });

  it('render with no Markdown or generator markup left over', () => {
    for (const [url, h] of html) {
      expect(text(h), url).not.toMatch(/&lt;!--|\*\*|\]\(|\|---/);
      expect(h, url).not.toContain('Diagram error');
    }
  });

  it('link only to pages and headings that exist on the site', () => {
    for (const [url, h] of html) {
      for (const [, href] of h.matchAll(/href="((?:\/docs|#)[^"]*)"/g)) {
        const [path, anchor] = href.split('#');
        const target = html.get(path || url);
        expect(target, `${url} links to ${href}`).toBeDefined();
        if (anchor) expect(target, `${url} links to ${href}`).toContain(`id="${anchor}"`);
      }
    }
  });
});

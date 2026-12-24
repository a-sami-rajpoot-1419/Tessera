import 'server-only';
import { AUTHOR } from '../author';
import { DOCS_HOME } from '../client/doc-links';
import { REPO_URL } from '../client/links';
import { type DocPage, docGroups, docPages } from '../docs';

// The documentation as plain Markdown, for AI agents and other tools (https://llmstxt.org).

export const markdownPath = (slug: string) => (slug === DOCS_HOME ? '/docs.md' : `/docs/${slug}.md`);

/** A page's text with links that work away from the site. */
export const markdown = (doc: DocPage, site: string) => doc.body.replace(/\]\(\//g, `](${site}/`);

const INTRO = `# Tessera

> An open-source relayer network for messages between chains that cannot read each other's state. Each chain verifies the other's consensus with a light client, so no relayer can forge a message while one honest watcher is online. It connects Ethereum Sepolia and a Cosmos testnet.

- Test networks only. It holds no real funds and has had no external audit.
- tUSDC, a test-token bridge, is the first application. The project is the message layer and relayers beneath it.
- Created by ${AUTHOR.name} (${AUTHOR.portfolio}). Apache-2.0: free to use, with credit to the author.
`;

export function llmsTxt(site: string): string {
  const groups = docGroups.map(
    (g) => `## ${g.title}\n\n${g.pages.map((p) => `- [${p.title}](${site}${markdownPath(p.slug)}): ${p.description}`).join('\n')}`,
  );
  const more = `## Optional

- [Everything above in one file](${site}/llms-full.txt)
- [Benchmarks](${site}/benchmark): gas and latency, with the raw data behind each figure
- [About the author and project](${site}/about)
- [Source code](${REPO_URL})`;
  return `${[INTRO.trimEnd(), ...groups, more].join('\n\n')}\n`;
}

export const llmsFullTxt = (site: string) =>
  `${INTRO}\n${docPages.map((p) => `<!-- ${site}${markdownPath(p.slug)} -->\n\n${markdown(p, site)}`).join('\n')}`;

export function textResponse(body: string, type: 'text/plain' | 'text/markdown', headers: Record<string, string> = {}) {
  return new Response(body, {
    headers: { 'content-type': `${type}; charset=utf-8`, 'cache-control': 'public, max-age=3600', ...headers },
  });
}

import 'server-only';
import { AUTHOR, LICENSE_URL } from '../author';
import { DOCS_HOME } from '../client/doc-links';
import { REPO_URL } from '../client/links';
import type { DocPage } from '../docs';
import { serverEnv } from './env';

// schema.org descriptions of the project and its author. One @id per thing, so every page
// that mentions the author or the project points at the same one.
const id = (fragment: string) => `${serverEnv().siteUrl ?? ''}/about#${fragment}`;

export const person = () => ({
  '@type': 'Person',
  '@id': id('author'),
  name: AUTHOR.name,
  jobTitle: AUTHOR.role,
  url: AUTHOR.portfolio,
  sameAs: [AUTHOR.github, AUTHOR.linkedin, AUTHOR.x],
});

export const project = () => ({
  '@type': 'SoftwareSourceCode',
  '@id': id('project'),
  name: 'Tessera',
  description:
    'An open-source relayer network for messages between Ethereum and Cosmos chains. Each chain verifies the other with a light client. Runs on test networks only.',
  codeRepository: REPO_URL,
  programmingLanguage: ['Solidity', 'Rust', 'Go', 'TypeScript'],
  license: LICENSE_URL,
  author: person(),
});

export const article = (doc: DocPage, url?: string) => ({
  '@type': 'TechArticle',
  headline: doc.title,
  description: doc.description,
  ...(url && { url }),
  license: LICENSE_URL,
  author: person(),
  about: { '@id': id('project') },
});

export const website = () => ({
  '@type': 'WebSite',
  '@id': `${serverEnv().siteUrl ?? ''}/#website`,
  name: 'Tessera',
  ...(serverEnv().siteUrl && { url: serverEnv().siteUrl }),
  about: { '@id': id('project') },
  publisher: { '@id': id('author') },
});

export const breadcrumbs = (doc: DocPage, url?: string) => ({
  '@type': 'BreadcrumbList',
  itemListElement: [
    { name: 'Tessera', item: serverEnv().siteUrl },
    { name: 'Documentation', item: `${serverEnv().siteUrl ?? ''}/docs` },
    ...(doc.slug === DOCS_HOME ? [] : [{ name: doc.title, item: url }]),
  ].map((x, i) => ({ '@type': 'ListItem', position: i + 1, name: x.name, ...(x.item && { item: x.item }) })),
});

/** The FAQ page's own questions and answers: each second-level heading and the text below it. */
export const faq = (doc: DocPage) => ({
  '@type': 'FAQPage',
  mainEntity: faqEntries(doc.body).map(({ question, answer }) => ({
    '@type': 'Question',
    name: question,
    acceptedAnswer: { '@type': 'Answer', text: answer },
  })),
});

export function faqEntries(body: string): { question: string; answer: string }[] {
  return body
    .split(/^## /m)
    .slice(1)
    .map((section) => {
      const end = section.indexOf('\n');
      const answer = section
        .slice(end)
        .replace(/<!--.*?-->/g, '')
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
        .replace(/\s+/g, ' ')
        .trim();
      return { question: section.slice(0, end).trim(), answer };
    });
}

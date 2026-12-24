import 'server-only';
import { AUTHOR, LICENSE_URL } from '../author';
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
  sameAs: [AUTHOR.github, AUTHOR.linkedin],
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

import type { Metadata } from 'next';
import { notFound } from 'next/navigation';
import { DOCS_HOME } from '@/lib/client/doc-links';
import { findDoc } from '@/lib/docs';
import { markdownPath } from '@/lib/server/agent-docs';
import { canonical } from '@/lib/server/metadata';
import { DocArticle } from './_components/DocArticle';

export async function generateMetadata(): Promise<Metadata> {
  return {
    title: 'Documentation',
    description: 'How Tessera works, how to run it, and what it does and does not guarantee.',
    alternates: { canonical: await canonical(), types: { 'text/markdown': markdownPath(DOCS_HOME) } },
  };
}

export default function DocsHome() {
  const doc = findDoc(DOCS_HOME);
  if (!doc) notFound();
  return <DocArticle doc={doc} />;
}

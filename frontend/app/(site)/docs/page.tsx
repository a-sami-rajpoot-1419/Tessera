import type { Metadata } from 'next';
import { notFound } from 'next/navigation';
import { DOCS_HOME } from '@/lib/client/doc-links';
import { findDoc } from '@/lib/docs';
import { DocArticle } from './_components/DocArticle';

export const metadata: Metadata = {
  title: 'Documentation',
  description: 'How Tessera works, how to run it, and what it does and does not guarantee.',
};

export default function DocsHome() {
  const doc = findDoc(DOCS_HOME);
  if (!doc) notFound();
  return <DocArticle doc={doc} />;
}

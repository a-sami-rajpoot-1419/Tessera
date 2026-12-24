import type { Metadata } from 'next';
import { notFound, redirect } from 'next/navigation';
import { DOCS_HOME, docHref } from '@/lib/client/doc-links';
import { docPages, findDoc } from '@/lib/docs';
import { markdownPath } from '@/lib/server/agent-docs';
import { canonical } from '@/lib/server/metadata';
import { DocArticle } from '../_components/DocArticle';

type Props = { params: Promise<{ slug: string }> };

export function generateStaticParams() {
  return docPages.filter((p) => p.slug !== DOCS_HOME).map(({ slug }) => ({ slug }));
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const doc = findDoc((await params).slug);
  if (!doc) return {};
  return {
    title: doc.title,
    description: doc.description,
    alternates: { canonical: await canonical(), types: { 'text/markdown': markdownPath(doc.slug) } },
  };
}

export default async function DocPage({ params }: Props) {
  const { slug } = await params;
  if (slug === DOCS_HOME) redirect(docHref(slug));
  const doc = findDoc(slug);
  if (!doc) notFound();
  return <DocArticle doc={doc} />;
}

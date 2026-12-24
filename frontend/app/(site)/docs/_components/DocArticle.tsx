import Link from 'next/link';
import { JsonLd } from '@/components/JsonLd';
import { docHref } from '@/lib/client/doc-links';
import { REPO_URL } from '@/lib/client/links';
import { docPages, type DocPage } from '@/lib/docs';
import { markdownPath } from '@/lib/server/agent-docs';
import { canonical } from '@/lib/server/metadata';
import { article, breadcrumbs, faq } from '@/lib/server/structured-data';
import { DocMarkdown } from './DocMarkdown';

export async function DocArticle({ doc }: { doc: DocPage }) {
  const url = await canonical();
  const at = docPages.indexOf(doc);
  const prev = docPages[at - 1];
  const next = docPages[at + 1];
  const step = 'flex min-h-11 flex-1 basis-56 flex-col justify-center rounded-md border border-stone-800 bg-stone-900/60 px-5 py-3 hover:border-stone-700';
  return (
    <>
      <JsonLd data={{ '@graph': [article(doc, url), breadcrumbs(doc, url), ...(doc.slug === 'faq' ? [faq(doc)] : [])] }} />
      <article className="max-w-4xl">
        <DocMarkdown body={doc.body} />
      </article>
      <nav aria-label="Previous and next page" className="mt-14 flex max-w-4xl flex-wrap gap-4">
        {prev && (
          <Link href={docHref(prev.slug)} className={step}>
            <span className="text-xs text-stone-400">Previous</span>
            <span className="text-stone-100">{prev.title}</span>
          </Link>
        )}
        {next && (
          <Link href={docHref(next.slug)} className={`${step} text-right`}>
            <span className="text-xs text-stone-400">Next</span>
            <span className="text-stone-100">{next.title}</span>
          </Link>
        )}
      </nav>
      <p className="mt-6 text-sm text-stone-400">
        <a href={`${REPO_URL}/blob/main/${doc.source}`} rel="noreferrer noopener">
          View this page on GitHub
        </a>
        {' · '}
        <a href={markdownPath(doc.slug)}>Read it as Markdown</a>
      </p>
    </>
  );
}

import Link from 'next/link';
import { docHref } from '@/lib/client/doc-links';
import { REPO_URL } from '@/lib/client/links';
import { docPages, type DocPage } from '@/lib/docs';
import { DocMarkdown } from './DocMarkdown';

export function DocArticle({ doc }: { doc: DocPage }) {
  const at = docPages.indexOf(doc);
  const prev = docPages[at - 1];
  const next = docPages[at + 1];
  const step = 'flex min-h-11 flex-1 basis-56 flex-col justify-center rounded-md border border-stone-800 bg-stone-900/60 px-5 py-3 hover:border-stone-700';
  return (
    <>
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
      </p>
    </>
  );
}

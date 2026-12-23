import Link from 'next/link';
import { isValidElement } from 'react';
import Markdown, { type Components } from 'react-markdown';
import rehypeSlug from 'rehype-slug';
import remarkGfm from 'remark-gfm';
import Mermaid from '@/components/Mermaid';

const h = 'scroll-mt-6 text-stone-100';

const components: Components = {
  h1: ({ id, children }) => (
    <h1 id={id} className={`${h} mb-6 font-display text-4xl leading-[1.1] sm:text-5xl`}>{children}</h1>
  ),
  h2: ({ id, children }) => (
    <h2 id={id} className={`${h} mb-4 mt-12 border-t border-stone-800 pt-8 font-display text-3xl`}>{children}</h2>
  ),
  h3: ({ id, children }) => <h3 id={id} className={`${h} mb-3 mt-8 text-lg font-medium`}>{children}</h3>,
  h4: ({ id, children }) => <h4 id={id} className={`${h} mb-2 mt-6 font-medium`}>{children}</h4>,
  p: ({ children }) => <p className="mb-4 leading-relaxed text-stone-300">{children}</p>,
  a: ({ href = '', children }) =>
    href.startsWith('/') ? (
      <Link href={href}>{children}</Link>
    ) : (
      <a href={href} rel="noreferrer noopener">{children}</a>
    ),
  strong: ({ children }) => <strong className="font-medium text-stone-100">{children}</strong>,
  ul: ({ children }) => <ul className="mb-4 list-disc space-y-1.5 pl-6 leading-relaxed text-stone-300 marker:text-stone-500">{children}</ul>,
  ol: ({ children, start }) => (
    <ol start={start} className="mb-4 list-decimal space-y-1.5 pl-6 leading-relaxed text-stone-300 marker:text-stone-500">{children}</ol>
  ),
  li: ({ children }) => <li className="pl-1 [&>p]:mb-2">{children}</li>,
  blockquote: ({ children }) => <blockquote className="mb-4 border-l-2 border-orange-400/60 pl-4">{children}</blockquote>,
  hr: () => null, // section headings carry their own rule
  table: ({ children }) => (
    // Focusable, so a keyboard can scroll a table wider than the screen.
    <div className="mb-6 overflow-x-auto" tabIndex={0} role="region" aria-label="Table">
      <table className="w-full min-w-[520px] text-sm">{children}</table>
    </div>
  ),
  thead: ({ children }) => (
    <thead className="border-b border-stone-800 text-left font-mono text-[11px] uppercase tracking-wider text-stone-400">{children}</thead>
  ),
  tr: ({ children }) => <tr className="border-b border-stone-800/50">{children}</tr>,
  th: ({ children, style }) => <th scope="col" style={style} className="px-3 py-2.5 font-normal">{children}</th>,
  td: ({ children, style }) => <td style={style} className="px-3 py-3 align-top text-stone-300 first:[&_code]:whitespace-nowrap">{children}</td>,
  code: ({ children }) => (
    <code className="rounded-sm bg-stone-900 px-1 py-0.5 font-mono text-[0.88em] text-stone-200 [overflow-wrap:anywhere]">{children}</code>
  ),
  pre: ({ children }) => {
    const code = isValidElement<{ className?: string; children?: React.ReactNode }>(children) ? children.props : undefined;
    const text = String(code?.children ?? '');
    if (code?.className === 'language-mermaid') return <Mermaid chart={text} />;
    return (
      <pre tabIndex={0} className="mb-4 overflow-x-auto rounded-sm border border-stone-800 bg-stone-950 p-4 font-mono text-xs leading-relaxed text-stone-300">
        {text.replace(/\n$/, '')}
      </pre>
    );
  },
};

/** Renders a documentation page. Raw HTML in the Markdown is not rendered. */
export function DocMarkdown({ body }: { body: string }) {
  return (
    <Markdown remarkPlugins={[remarkGfm]} rehypePlugins={[rehypeSlug]} components={components}>
      {body}
    </Markdown>
  );
}

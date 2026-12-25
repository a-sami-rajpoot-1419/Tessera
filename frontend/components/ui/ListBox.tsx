'use client';

import type { ReactNode } from 'react';
import { count } from '@/lib/client/format';
import { cn } from '@/lib/utils';

/** Rows on one page of a list. */
export const PAGE_ROWS = 20;

const pagerButton =
  'min-h-11 rounded-lg border border-stone-700 px-3.5 text-sm text-stone-100 hover:border-orange-400 disabled:cursor-default disabled:border-stone-800 disabled:text-stone-500';

/**
 * The frame for a list that grows with data. The rows scroll inside it under a fixed heading
 * row, and older ones are on further pages, so the page around it keeps its size. Once there
 * is a second page the height is fixed, so the pager stays put on a short last page.
 */
export function ListBox({
  label,
  page,
  rows,
  hasMore,
  onPage,
  busy = false,
  note,
  height = 'normal',
  children,
}: {
  label: string;
  /** 0 is the first page. */
  page: number;
  /** Rows on this page. */
  rows: number;
  hasMore: boolean;
  onPage: (page: number) => void;
  /** Another page is loading and the old rows are still shown. */
  busy?: boolean;
  /** Said beside the position, e.g. where the list ends. */
  note?: ReactNode;
  height?: 'normal' | 'short';
  children: ReactNode;
}) {
  const paged = page > 0 || hasMore;
  const size = height === 'short' ? (paged ? 'h-[26rem]' : 'max-h-[26rem]') : paged ? 'h-[36rem]' : 'max-h-[36rem]';
  return (
    <div className="overflow-hidden rounded-[10px] border border-stone-800 bg-stone-900">
      <div
        // A new page starts at its first row.
        key={page}
        role="region"
        aria-label={label}
        aria-busy={busy}
        tabIndex={0}
        className={cn('list-scroll relative overflow-auto outline-none', size, busy && 'opacity-60')}
      >
        {children}
      </div>
      {paged && (
        <nav aria-label={`${label}: pages`} className="flex flex-wrap items-center justify-between gap-3 border-t border-stone-800 px-4 py-3">
          <p role="status" className="font-mono text-xs text-stone-400">
            {busy ? 'Loading…' : rows === 0 ? 'No more rows' : `Rows ${count(page * PAGE_ROWS + 1)}–${count(page * PAGE_ROWS + rows)}`}
            {!busy && note && <> · {note}</>}
          </p>
          <div className="flex gap-2">
            <button type="button" className={pagerButton} disabled={page === 0 || busy} onClick={() => onPage(page - 1)}>
              ← Previous
            </button>
            <button type="button" className={pagerButton} disabled={!hasMore || busy} onClick={() => onPage(page + 1)}>
              Next →
            </button>
          </div>
        </nav>
      )}
    </div>
  );
}

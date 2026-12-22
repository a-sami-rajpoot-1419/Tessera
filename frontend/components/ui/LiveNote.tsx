'use client';

import type { Live } from '@/lib/client/live';
import { ago } from '@/lib/client/format';
import { Button } from './Button';
import { Notice } from './Notice';
import { useNow } from './use-now';

/** "source · refreshed 6 s ago", or that the data is stale. */
export function Freshness({ live, source }: { live: Live<unknown>; source: string }) {
  const now = useNow();
  if (!live.updatedAt) return <span>{source}</span>;
  return (
    <span>
      {source} · {live.error ? <span className="text-amber-400">last read {ago(live.updatedAt, now)}</span> : `refreshed ${ago(live.updatedAt, now)}`}
    </span>
  );
}

/**
 * The failure banner for a live read: retrying in the background, or stopped with a retry
 * button. With older data still on screen it says so instead of hiding it.
 */
export function LiveError({ live, what }: { live: Live<unknown>; what: string }) {
  const e = live.error;
  if (!e) return null;
  const ref = e.ref ? <span className="font-mono"> · ref {e.ref.slice(0, 8)}</span> : null;
  const kept = live.updatedAt ? ' The figures below are from the last successful read.' : '';
  if (live.gaveUp || !e.retryable) {
    return (
      <Notice
        tone="error"
        title={`Couldn’t load ${what}`}
        action={
          <Button size="sm" onClick={live.retry}>
            Try again
          </Button>
        }
      >
        {e.message}
        {live.gaveUp ? ' Stopped retrying after 10 minutes.' : ''}
        {kept}
        {ref}
      </Notice>
    );
  }
  return (
    <Notice tone="wait" title={`Having trouble loading ${what}`}>
      {e.message} Retrying automatically{e.retryAfter ? ` in ${e.retryAfter} s` : ''}.{kept}
      {ref}
    </Notice>
  );
}

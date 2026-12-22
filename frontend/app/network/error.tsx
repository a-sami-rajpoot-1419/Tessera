'use client';

import { Button } from '@/components/ui/Button';
import { Notice } from '@/components/ui/Notice';

// A render error inside the console. Data failures are handled where they are read; this
// catches the unexpected, keeps the header usable and offers a retry.
export default function ConsoleError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  return (
    <Notice
      tone="error"
      title="This page failed to load"
      action={
        <Button size="sm" onClick={reset}>
          Try again
        </Button>
      }
    >
      Something went wrong while showing it.{error.digest ? <span className="font-mono"> · ref {error.digest}</span> : null}
    </Notice>
  );
}

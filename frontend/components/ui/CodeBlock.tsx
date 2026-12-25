'use client';

import { useState } from 'react';
import { cn } from '@/lib/utils';

const LABEL = { idle: 'Copy', copied: 'Copied', failed: 'Select the text to copy' };

/**
 * A block of commands or code. The copy button shows on hover and on keyboard focus, and always
 * on a touch screen, where the text starts below it.
 */
export function CodeBlock({ text, className }: { text: string; className?: string }) {
  const [state, setState] = useState<keyof typeof LABEL>('idle');
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setState('copied');
    } catch {
      setState('failed'); // refused by the browser: the button says what to do instead
    }
    window.setTimeout(() => setState('idle'), 2000);
  };
  return (
    <div className={cn('group/code relative', className)}>
      <pre
        tabIndex={0}
        className="m-0 overflow-x-auto rounded-md border border-l-2 border-stone-600 border-l-orange-400 bg-stone-800 p-4 font-mono text-[13px] leading-relaxed text-stone-100 [@media(hover:none)]:pt-14"
      >
        {text}
      </pre>
      <button
        type="button"
        onClick={copy}
        aria-live="polite"
        className={cn(
          'absolute right-2 top-2 rounded border border-stone-500 bg-stone-700 px-2.5 py-1 font-mono text-xs text-stone-100 transition-opacity hover:border-orange-400 hover:text-orange-200',
          'focus-visible:opacity-100 group-hover/code:opacity-100 [@media(hover:none)]:min-h-10 [@media(hover:none)]:opacity-100',
          state === 'idle' ? 'opacity-0' : 'opacity-100',
        )}
      >
        {LABEL[state]}
      </button>
    </div>
  );
}

'use client';

import { useState } from 'react';
import { short } from '@/lib/client/format';

/** A shortened hash or address: full value on hover and for copying, linked when `href`. */
export function Hash({ value, href, label }: { value: string; href?: string | null; label?: string }) {
  const [copied, setCopied] = useState(false);
  const text = label ?? short(value);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // Clipboard refused (permissions, insecure context): the full value stays in the title.
      setCopied(false);
    }
  };
  return (
    <span className="inline-flex items-center gap-1.5 font-mono whitespace-nowrap">
      {href ? (
        <a href={href} target="_blank" rel="noreferrer noopener" title={value}>
          {text} <span aria-hidden="true">↗</span>
        </a>
      ) : (
        <span title={value}>{text}</span>
      )}
      <button
        type="button"
        onClick={copy}
        aria-label={`Copy ${value}`}
        className="rounded px-1 text-xs text-stone-500 hover:text-stone-200"
      >
        {copied ? '✓' : '⧉'}
      </button>
    </span>
  );
}

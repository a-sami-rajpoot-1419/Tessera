'use client';

import { useEffect, useRef } from 'react';

// Cloudflare Turnstile, rendered explicitly. Its script is fetched only when a visitor opens
// the check, so no other page or visit contacts Cloudflare.

const SCRIPT_URL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';

type Api = {
  render: (
    el: HTMLElement,
    options: {
      sitekey: string;
      action: string;
      theme: 'dark';
      callback: (token: string) => void;
      'error-callback': () => boolean;
      'expired-callback': () => void;
      'timeout-callback': () => void;
    },
  ) => string | undefined;
  remove: (id: string) => void;
};

const api = () => (window as { turnstile?: Api }).turnstile;

let loading: Promise<Api> | undefined;

function load(): Promise<Api> {
  loading ??= new Promise<Api>((resolve, reject) => {
    const s = document.createElement('script');
    s.src = SCRIPT_URL;
    s.async = true;
    s.onload = () => {
      const t = api();
      if (t) resolve(t);
      else reject(new Error('Turnstile loaded without its API'));
    };
    s.onerror = () => reject(new Error('Turnstile could not be loaded'));
    document.head.append(s);
  }).catch((err) => {
    loading = undefined; // a blocked or failed load can be tried again
    throw err;
  });
  return loading;
}

export function Turnstile({
  siteKey,
  onToken,
  onError,
  onExpire,
}: {
  siteKey: string;
  onToken: (token: string) => void;
  onError: () => void;
  onExpire: () => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const handlers = useRef({ onToken, onError, onExpire });
  useEffect(() => {
    handlers.current = { onToken, onError, onExpire };
  });
  useEffect(() => {
    let id: string | undefined;
    let gone = false;
    load().then(
      (t) => {
        if (gone || !box.current) return;
        id = t.render(box.current, {
          sitekey: siteKey,
          action: 'forge-header',
          theme: 'dark',
          callback: (token) => handlers.current.onToken(token),
          'error-callback': () => {
            handlers.current.onError();
            return true;
          },
          // The check was left unanswered. Closing it lets the visitor start again.
          'expired-callback': () => handlers.current.onExpire(),
          'timeout-callback': () => handlers.current.onExpire(),
        });
      },
      () => {
        if (!gone) handlers.current.onError();
      },
    );
    return () => {
      gone = true;
      if (id !== undefined) api()?.remove(id);
    };
  }, [siteKey]);
  return <div ref={box} className="min-h-[65px]" />;
}

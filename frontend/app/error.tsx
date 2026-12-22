'use client';

// Last-resort boundary for a page outside the apps' own boundaries.
export default function RootError({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  return (
    <main role="alert" className="mx-auto max-w-xl flex-1 px-6 py-24 text-center">
      <h1 className="font-display text-5xl">This page failed to load</h1>
      <p className="mt-3 text-stone-400">
        Something went wrong while showing it.{error.digest ? <span className="font-mono"> ref {error.digest}</span> : null}
      </p>
      <button
        type="button"
        onClick={reset}
        className="mt-6 min-h-11 rounded-lg bg-orange-500 px-4 font-semibold text-stone-900 hover:bg-orange-400"
      >
        Try again
      </button>
    </main>
  );
}

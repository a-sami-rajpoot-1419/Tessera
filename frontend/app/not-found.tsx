import Link from 'next/link';

export default function NotFound() {
  return (
    <main className="mx-auto max-w-xl flex-1 px-6 py-24 text-center">
      <h1 className="font-display text-6xl">Not found</h1>
      <p className="mt-3 text-stone-400">There is no page at this address.</p>
      <Link href="/" className="mt-6 inline-block text-orange-400">
        Home →
      </Link>
    </main>
  );
}

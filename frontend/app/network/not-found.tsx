import Link from 'next/link';

export default function ConsoleNotFound() {
  return (
    <div className="py-16 text-center">
      <h1 className="font-display text-5xl">Not found</h1>
      <p className="mt-3 text-stone-400">There is no console page at this address.</p>
      <Link href="/network" className="mt-6 inline-block">
        Network overview →
      </Link>
    </div>
  );
}

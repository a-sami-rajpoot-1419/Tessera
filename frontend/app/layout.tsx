import type { Metadata, Viewport } from 'next';
import { connection } from 'next/server';
import { Instrument_Serif } from 'next/font/google';
import { AUTHOR } from '@/lib/author';
import { serverEnv } from '@/lib/server/env';
import { canonical } from '@/lib/server/metadata';
import { googleVerification, indexable } from '@/lib/server/seo';
import './globals.css';

const instrumentSerif = Instrument_Serif({
  subsets: ['latin'],
  weight: '400',
  style: ['normal', 'italic'],
  variable: '--font-instrument-serif',
  display: 'swap',
});

export async function generateMetadata(): Promise<Metadata> {
  const env = serverEnv();
  const url = await canonical();
  return {
    ...(env.siteUrl && { metadataBase: new URL(env.siteUrl) }),
    title: {
      default: 'Tessera — light-client interoperability',
      template: '%s · Tessera',
    },
    description:
      'Tessera carries messages between Ethereum and Cosmos testnets. Each chain checks the other with a light client, and every message is proven on arrival.',
    applicationName: 'Tessera',
    authors: [{ name: AUTHOR.name, url: AUTHOR.portfolio }],
    creator: AUTHOR.name,
    alternates: { canonical: url },
    // Without a title or description of their own, previews use the page's.
    openGraph: { type: 'website', locale: 'en_US', siteName: 'Tessera', url },
    twitter: { card: 'summary_large_image', creator: AUTHOR.x.replace('https://x.com/', '@') },
    robots: { index: indexable(env), follow: indexable(env) },
    verification: { google: googleVerification(env) },
  };
}

export const viewport: Viewport = {
  width: 'device-width',
  initialScale: 1,
  themeColor: '#0c0a09',
};

export default async function RootLayout({ children }: { children: React.ReactNode }) {
  // proxy.ts sends a per-request CSP nonce, which Next.js adds to its scripts only when a
  // page is rendered per request. This opts every page into that.
  await connection();
  return (
    // data-scroll-behavior: Next.js turns smooth scrolling off while it opens a page. Without it
    // the scroll to the top is still animating when Next.js checks it, and the page opens lower down.
    <html lang="en" data-scroll-behavior="smooth" className={`${instrumentSerif.variable} h-full`} suppressHydrationWarning>
      <body className="min-h-full flex flex-col bg-[#0c0a09] text-stone-100 antialiased">{children}</body>
    </html>
  );
}

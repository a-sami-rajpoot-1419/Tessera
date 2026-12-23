import type { Metadata, Viewport } from 'next';
import { connection } from 'next/server';
import { Instrument_Serif } from 'next/font/google';
import './globals.css';

const instrumentSerif = Instrument_Serif({
  subsets: ['latin'],
  weight: '400',
  style: ['normal', 'italic'],
  variable: '--font-instrument-serif',
  display: 'swap',
});

export const metadata: Metadata = {
  title: {
    default: 'Tessera — light-client interoperability',
    template: '%s · Tessera',
  },
  description:
    'Tessera carries messages between an Ethereum and a Cosmos testnet. Each chain verifies the other with a light client, and every message is proven against the other chain’s state.',
  openGraph: {
    type: 'website',
    locale: 'en_US',
    siteName: 'Tessera',
    title: 'Tessera — light-client interoperability',
    description: 'Each chain checks the other. Nobody to trust in between.',
  },
  robots: { index: true, follow: true },
};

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
    <html lang="en" className={`${instrumentSerif.variable} h-full`} suppressHydrationWarning>
      <body className="min-h-full flex flex-col bg-[#0c0a09] text-stone-100 antialiased">{children}</body>
    </html>
  );
}

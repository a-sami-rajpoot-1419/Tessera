import type { Metadata } from 'next';
import { AppProviders } from '@/components/ui/AppProviders';
import { SiteFooter } from '@/components/ui/SiteChrome';
import { publicConfig } from '@/lib/server/public-config';
import { ConsoleHeader } from './_components/ConsoleHeader';

export const metadata: Metadata = {
  title: { default: 'Network console', template: '%s · Tessera network' },
  description: 'Relayers, headers, bonds and slashing of the Tessera network, read live from the chains and the index.',
};

export default async function NetworkLayout({ children }: { children: React.ReactNode }) {
  const config = await publicConfig();
  return (
    <AppProviders config={config}>
      <ConsoleHeader />
      <main id="main" className="relative z-10 mx-auto w-full max-w-[1232px] flex-1 px-6 pt-12 pb-16">
        {children}
      </main>
      <SiteFooter />
    </AppProviders>
  );
}

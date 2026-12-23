import type { Metadata } from 'next';
import { AppProviders } from '@/components/ui/AppProviders';
import { SiteFooter } from '@/components/ui/SiteChrome';
import { NeutronWalletProvider } from '@/lib/client/keplr';
import { deployment } from '@/lib/server/deployment';
import { publicConfig } from '@/lib/server/public-config';
import { TusdcHeader } from './_components/TusdcHeader';

export async function generateMetadata(): Promise<Metadata> {
  const { name } = (await deployment()).neutron.chain;
  return {
    title: { default: 'tUSDC bridge', template: '%s · tUSDC on Tessera' },
    description: `Move test USDC between Sepolia and ${name}, proven against each chain’s consensus.`,
  };
}

export default async function TusdcLayout({ children }: { children: React.ReactNode }) {
  const config = await publicConfig();
  return (
    <AppProviders config={config}>
      <NeutronWalletProvider>
        <TusdcHeader />
        <main id="main" className="relative z-10 mx-auto w-full max-w-[1232px] flex-1 px-6 pt-10 pb-16 sm:pt-14">
          {children}
        </main>
        <SiteFooter />
      </NeutronWalletProvider>
    </AppProviders>
  );
}

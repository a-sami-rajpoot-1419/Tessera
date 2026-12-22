import { AppProviders } from '@/components/ui/AppProviders';
import { SiteFooter, SiteHeader } from '@/components/ui/SiteChrome';
import { publicConfig } from '@/lib/server/public-config';

export const metadata = { title: 'tUSDC bridge' };

export default async function TusdcLayout({ children }: { children: React.ReactNode }) {
  const config = await publicConfig();
  return (
    <AppProviders config={config}>
      <SiteHeader />
      <main className="relative z-10 mx-auto w-full max-w-[1232px] flex-1 px-6 pt-16">{children}</main>
      <SiteFooter />
    </AppProviders>
  );
}

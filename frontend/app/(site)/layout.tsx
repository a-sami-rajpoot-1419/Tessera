import { AppProviders } from '@/components/ui/AppProviders';
import { SiteFooter, SiteHeader } from '@/components/ui/SiteChrome';
import { publicConfig } from '@/lib/server/public-config';

// The landing page and the shared pages (docs, benchmarks) on the main host.
export default async function SiteLayout({ children }: { children: React.ReactNode }) {
  const config = await publicConfig();
  return (
    <AppProviders config={config}>
      <SiteHeader />
      <main className="relative z-10 flex-1">{children}</main>
      <SiteFooter />
    </AppProviders>
  );
}

import { JsonLd } from '@/components/JsonLd';
import { deployment } from '@/lib/server/deployment';
import { person, project, website } from '@/lib/server/structured-data';
import { AppCard } from './_components/AppCard';
import { LiveState } from './_components/LiveState';

export const metadata = { title: { absolute: 'Tessera — light-client interoperability' } };

export default async function LandingPage() {
  const cosmos = (await deployment()).neutron.chain.name;
  return (
    <>
      <JsonLd data={{ '@graph': [website(), project(), person()] }} />
      <section className="mx-auto max-w-[1232px] px-6 pt-24 pb-14 text-center">
        <div className="font-mono text-xs tracking-[0.25em] text-orange-400">— LIGHT-CLIENT INTEROPERABILITY —</div>
        <h1 className="mt-7 font-display text-5xl leading-none text-stone-100 sm:text-7xl lg:text-[84px]">
          Each chain checks the other.
          <br />
          <span className="text-stone-400 italic">Nobody to trust in between.</span>
        </h1>
        <p className="mx-auto mt-7 max-w-[680px] text-lg leading-relaxed text-stone-300">
          Tessera carries messages between Sepolia and {cosmos}. Sepolia verifies {cosmos}&apos;s validator signatures,{' '}
          {cosmos} verifies Ethereum&apos;s sync committee, and every message is proven against the other chain&apos;s
          state.
        </p>
      </section>
      <section aria-label="The two apps" className="mx-auto grid max-w-[1232px] gap-6 px-6 md:grid-cols-2">
        <AppCard
          app="network"
          eyebrow="FOR OPERATORS"
          title="Network console"
          body="Run a relayer: onboard with a bond, watch every relayer’s sync and activity, track bonds, locked headers, challenges and slashes."
          points={['Onboard a relayer', 'Sync and heartbeat', 'Headers and challenges', 'Bonds and slashing']}
          cta="Open the console"
        />
        <AppCard
          app="tusdc"
          eyebrow="THE FIRST APP"
          title="tUSDC bridge"
          body={`Lock tUSDC on Sepolia, receive it on ${cosmos}, and back. Track each transfer stage by stage, or deliver it yourself from your own wallet.`}
          points={['Bridge both directions', 'Live transfer tracker', 'Self-delivery', 'Test-token faucet']}
          cta="Launch the app"
        />
      </section>
      <LiveState />
    </>
  );
}

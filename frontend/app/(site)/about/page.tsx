import type { Metadata } from 'next';
import Link from 'next/link';
import { JsonLd } from '@/components/JsonLd';
import { Panel, SectionRule } from '@/components/ui/Section';
import { AUTHOR, LICENSE_URL, NOTICE_URL } from '@/lib/author';
import { REPO_URL } from '@/lib/client/links';
import { canonical } from '@/lib/server/metadata';
import { person, project } from '@/lib/server/structured-data';

export const metadata: Metadata = {
  title: 'About',
  description: `Why Tessera exists, who built it, and how to use and credit it. Built by ${AUTHOR.name}.`,
};

const LINKS = [
  { label: 'Portfolio', href: AUTHOR.portfolio, text: AUTHOR.portfolio.replace('https://', '') },
  { label: 'GitHub', href: AUTHOR.github, text: AUTHOR.github.replace('https://', '') },
  { label: 'LinkedIn', href: AUTHOR.linkedin, text: AUTHOR.linkedin.replace('https://www.', '') },
  { label: 'X', href: AUTHOR.x, text: AUTHOR.x.replace('https://', '') },
  { label: 'Email', href: `mailto:${AUTHOR.email}`, text: AUTHOR.email },
];

const prose = 'm-0 leading-relaxed text-stone-300';

export default async function AboutPage() {
  return (
    <div className="mx-auto max-w-[1232px] px-6 pt-16 sm:pt-20">
      <JsonLd data={{ '@type': 'AboutPage', url: await canonical(), mainEntity: project(), author: person() }} />
      <div className="font-mono text-xs tracking-[0.25em] text-orange-400">— ABOUT —</div>
      <h1 className="mt-5 max-w-4xl font-display text-5xl leading-[1.05] text-stone-100 sm:text-6xl">
        How far can two chains get by checking each other?
      </h1>

      <div className="mt-12 grid items-start gap-10 lg:grid-cols-[minmax(0,1fr)_360px] lg:gap-16">
        <section aria-labelledby="why" className="flex flex-col gap-5">
          <h2 id="why" className="m-0 font-display text-3xl text-stone-100">Why I built it</h2>
          <p className={prose}>
            I wanted to build cross-chain communication that did not follow the usual path. Many bridges ask you to trust
            whoever stands in the middle. I wanted to find out what happens when nobody does.
          </p>
          <p className={prose}>
            I chose Ethereum and Cosmos because they are a hard pair. Cosmos chains already talk to each other through
            IBC, where each chain verifies the other. Ethereum has no built-in way to check the signatures Cosmos
            validators use, and checking a full set of them in a contract soon costs more than one transaction may spend.
            So Tessera accepts a block with a bond behind it, and lets anyone challenge a single signature.
          </p>
          <h2 className="m-0 mt-6 font-display text-3xl text-stone-100">The token bridge is not the project</h2>
          <p className={prose}>
            tUSDC is the first application, there to prove that the layer beneath it works. The project is that layer: a
            relayer network. Study how a chain proves its own state, build a verifier for it, deploy the contracts, and
            relayers can carry its messages too.
          </p>
          <p className={prose}>
            Today it connects one pair of test networks. In time it could join many, with developers deploying contracts
            on each and communicating between them.
          </p>
          <h2 className="m-0 mt-6 font-display text-3xl text-stone-100">Research, and a way to learn</h2>
          <p className={prose}>
            Tessera is also how I studied the core of blockchains: proofs, storage, memory, transactions and networking,
            and what it takes for two of them to communicate safely. The benchmarks are published with their data and
            method, so anyone can measure the results again.
          </p>
          <p className="m-0 flex flex-wrap gap-x-6 gap-y-2 pt-2">
            <Link href="/docs/whitepaper">Read the technical brief →</Link>
            <Link href="/docs/research-note">Research note →</Link>
            <Link href="/benchmark">Benchmarks →</Link>
          </p>
        </section>

        <Panel className="p-7">
          <div className="font-mono text-[11px] tracking-[0.2em] text-stone-400">BUILT BY</div>
          <h2 className="mt-3 mb-0 font-display text-3xl leading-tight text-stone-100">{AUTHOR.name}</h2>
          <p className="mt-1 mb-0 text-stone-400">{AUTHOR.role}</p>
          <dl className="m-0 mt-6 space-y-4 border-t border-stone-800 pt-5 text-sm">
            {LINKS.map((l) => (
              <div key={l.label}>
                <dt className="text-stone-400">{l.label}</dt>
                <dd className="m-0 mt-0.5 break-words">
                  <a href={l.href} rel="me noopener">{l.text}</a>
                </dd>
              </div>
            ))}
          </dl>
        </Panel>
      </div>

      <section aria-labelledby="use" className="mt-20">
        <SectionRule label="USING THIS WORK" id="use" />
        <div className="mt-6 grid gap-10 lg:grid-cols-[minmax(0,1fr)_360px] lg:gap-16">
          <div className="flex flex-col gap-4">
            <p className={prose}>
              Tessera is open source under <a href={LICENSE_URL} rel="license noopener">Apache-2.0</a>. You may use it,
              change it and build products on it. If you distribute it or something made from it, pass on the license and
              the credit in <a href={NOTICE_URL} rel="noopener">NOTICE</a>. If you only run it or draw on its design, please credit it too.
            </p>
            <p className={prose}>
              <Link href="/docs/licensing">What is original, what is third-party, and how to credit →</Link>
            </p>
          </div>
          <pre className="m-0 self-start whitespace-pre-wrap rounded-sm border border-stone-800 bg-stone-950 p-4 font-mono text-xs leading-relaxed text-stone-300 [overflow-wrap:anywhere]" aria-label="Credit line to copy">
            {`Built with Tessera\nby ${AUTHOR.name}\n${REPO_URL}`}
          </pre>
        </div>
      </section>
    </div>
  );
}

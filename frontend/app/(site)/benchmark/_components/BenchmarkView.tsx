'use client';

import { AlertCircle, AlertTriangle, ArrowUpRight, Clock } from 'lucide-react';
import { motion } from 'framer-motion';
import { Fragment } from 'react';
import Card from '@/components/Card';
import SectionLabel from '@/components/SectionLabel';
import { Stat } from '@/components/ui/Stat';
import { type BenchmarkSummary, type ChainReadProvenance, type LatencyRun, type Provenance, type Spread, type TestnetRun, measuredAt } from '@/lib/benchmarks';
import { count } from '@/lib/client/format';
import { REPO_URL } from '@/lib/client/links';
import { cn } from '@/lib/utils';
import GasCurve from './GasCurve';

const fade = (delay: number) => ({
  initial: { opacity: 0, y: 8 },
  animate: { opacity: 1, y: 0 },
  transition: { delay, duration: 0.4 },
});

const secs = (x: number) => `${x.toFixed(1)} s`;

/** Where a figure came from: the raw file (on main) and the commit it was measured at. */
function Source({ file, prov }: { file: string; prov: Provenance | ChainReadProvenance }) {
  return (
    <p className="mt-3 font-mono text-[11px] text-stone-500 break-all">
      <a className="underline decoration-stone-700 hover:text-stone-300" href={`${REPO_URL}/blob/main/${file}`}>
        {file}
      </a>{' '}
      {'commit' in prov && typeof prov.commit === 'string' ? (
        <>
          · measured at{' '}
          <a className="underline decoration-stone-700 hover:text-stone-300" href={`${REPO_URL}/commit/${prov.commit}`}>
            {prov.commit.slice(0, 7)}
          </a>{' '}
        </>
      ) : (
        <>· read from {String(prov.rpc)} </>
      )}
      · {measuredAt(prov)}
    </p>
  );
}

function Th({ children, right }: { children: React.ReactNode; right?: boolean }) {
  return <th className={cn('px-5 py-3.5', right ? 'text-right' : 'text-left')}>{children}</th>;
}

function Table({ head, children, minWidth }: { head: React.ReactNode; children: React.ReactNode; minWidth?: string }) {
  return (
    <Card className="overflow-x-auto">
      <table className={cn('w-full text-sm', minWidth)}>
        <thead className="border-b border-stone-800 bg-stone-950/40">
          <tr className="text-[10px] font-mono uppercase tracking-wider text-stone-500">{head}</tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </Card>
  );
}

function Row({ children, accent }: { children: React.ReactNode; accent?: boolean }) {
  return (
    <tr className={cn('border-b border-stone-800/60 last:border-0', accent && 'bg-orange-400/[0.03]')}>{children}</tr>
  );
}

function Num({ children, source, className }: { children: React.ReactNode; source: string; className?: string }) {
  return (
    <td className={cn('px-5 py-3 text-right font-mono text-stone-200 whitespace-nowrap', className)} data-source={source}>
      {children}
    </td>
  );
}

function SpreadRow({ name, s, source, accent }: { name: string; s: Spread; source: string; accent?: boolean }) {
  return (
    <Row accent={accent}>
      <td className={cn('px-5 py-3', accent ? 'text-stone-100 font-medium' : 'text-stone-300')}>{name}</td>
      <Num source={source}>
        {secs(s.median)}
        <span className="ml-2 text-stone-500">
          {secs(s.median_ci95[0])}–{secs(s.median_ci95[1])}
        </span>
      </Num>
      <Num source={source}>{secs(s.p90)}</Num>
      <Num source={source}>{secs(s.min)}</Num>
      <Num source={source}>{secs(s.max)}</Num>
    </Row>
  );
}

const STAGES = [
  { key: 'relay' as const, label: 'Header relayed', note: 'burn block → submitHeader block', bar: 'bg-sky-400' },
  { key: 'window' as const, label: 'Challenge window', note: 'submitHeader → finalize', bar: 'bg-amber-400' },
  { key: 'delivery' as const, label: 'Delivered', note: 'finalize → execute', bar: 'bg-emerald-400' },
];

function StageBar({ run }: { run: LatencyRun }) {
  const total = STAGES.reduce((a, s) => a + run.stages[s.key].median, 0);
  return (
    <div className="flex items-center gap-4">
      <span className="w-20 shrink-0 font-mono text-xs text-stone-400">W = {run.window} s</span>
      <div className="flex h-6 flex-1 overflow-hidden rounded-sm bg-stone-800/60" aria-hidden="true">
        {STAGES.map((s) => (
          <div key={s.key} className={s.bar} style={{ width: `${(100 * run.stages[s.key].median) / total}%` }} />
        ))}
      </div>
      <span className="w-20 shrink-0 text-right font-mono text-xs text-stone-300" data-source={`${run.source}:total.median`}>
        {secs(run.total.median)}
      </span>
    </div>
  );
}

const RUN_HEAD = (
  <>
    <Th>Measure</Th>
    <Th right>Median · 95% CI</Th>
    <Th right>p90</Th>
    <Th right>Min</Th>
    <Th right>Max</Th>
  </>
);

function TestnetDirection({ title, run, prov }: { title: string; run: TestnetRun; prov: BenchmarkSummary['testnet']['provenance'] }) {
  return (
    <div>
      <h3 className="mb-3 text-stone-200">
        {title} <span className="text-stone-500 text-sm">· {run.total.n} transfers</span>
      </h3>
      <Table minWidth="min-w-[720px]" head={RUN_HEAD}>
        <SpreadRow name="Sent → executed" s={run.total} source={`${run.source}:total`} accent />
        {run.stages.map((s) => (
          <SpreadRow key={s.id} name={s.label} s={s} source={`${run.source}:stages.${s.id}`} />
        ))}
      </Table>
      <p className="mt-3 flex flex-wrap gap-x-5 gap-y-1 text-xs text-stone-400">
        <span>Median gas from receipts:</span>
        {run.gas.map((g) => (
          <span key={g.id} data-source={`${run.source}:receipts.${g.id}`}>
            {g.id} on {g.chain === 'sepolia' ? prov.networks.sepolia_side : prov.networks.neutron_side}{' '}
            <span className="font-mono text-stone-200">{count(g.median)}</span>
          </span>
        ))}
      </p>
      <Source file={run.source} prov={prov} />
    </div>
  );
}

function BoldSection({
  number,
  title,
  color,
  icon: Icon,
  items,
}: {
  number: string;
  title: string;
  color: 'amber' | 'red' | 'emerald';
  icon: React.ComponentType<{ size?: number; strokeWidth?: number }>;
  items: React.ReactNode[];
}) {
  const c = {
    amber: { text: 'text-amber-400', border: 'border-amber-400/30', bg: 'bg-amber-400/5' },
    red: { text: 'text-red-400', border: 'border-red-400/30', bg: 'bg-red-400/5' },
    emerald: { text: 'text-emerald-400', border: 'border-emerald-400/30', bg: 'bg-emerald-400/5' },
  }[color];
  return (
    <div className="grid lg:grid-cols-[auto_1fr] gap-6 lg:gap-12 items-start">
      <div className={cn('flex items-center gap-4', c.text)}>
        <span className="font-display text-6xl leading-none opacity-40">{number}</span>
        <Icon size={28} strokeWidth={1.5} />
      </div>
      <div>
        <h2 className="font-display text-3xl sm:text-4xl text-stone-100 mb-5">{title}</h2>
        <div className="grid sm:grid-cols-2 gap-2.5">
          {items.map((item, i) => (
            <motion.div key={i} {...fade(i * 0.07)} className={cn('flex gap-3 p-4 border rounded-sm', c.bg, c.border)}>
              <span className={cn('font-mono text-xs shrink-0', c.text)}>{String(i + 1).padStart(2, '0')}</span>
              <span className="text-sm text-stone-200">{item}</span>
            </motion.div>
          ))}
        </div>
      </div>
    </div>
  );
}

export default function BenchmarkView({ data }: { data: BenchmarkSummary }) {
  const { sepolia, neutron } = data.gas;
  const runs = data.latency.neutronToSepolia;
  // The main campaign: the run with the most transfers (the shorter window on a tie).
  const base = runs.reduce<LatencyRun | undefined>(
    (best, r) => (!best || r.total.n > best.total.n || (r.total.n === best.total.n && r.window < best.window) ? r : best),
    undefined,
  );
  const small = sepolia.validators[0];
  const cost = data.cost;
  const live = data.testnet;
  const liveGas = live.n2s.gas.filter((g) => g.chain === 'sepolia').reduce((sum, g) => sum + g.median, 0);

  return (
    <div className="max-w-7xl mx-auto px-4 sm:px-6 py-10">
      <motion.div className="mb-8" {...fade(0)}>
        <div className="text-[10px] font-mono uppercase tracking-[0.2em] text-stone-500 mb-2">Benchmark</div>
        <h1 className="font-display text-4xl sm:text-5xl text-stone-100 mb-3">Measured, with the data behind it.</h1>
        <p className="text-stone-400 max-w-3xl">
          Gas and latency from runs of this repository&apos;s code. Every figure of ours links to the raw data it was
          computed from and the commit it was measured at. Other systems&apos; figures are{' '}
          <a className="underline decoration-stone-600 hover:text-stone-200" href="#other-systems">
            shown separately
          </a>
          , with their sources. The method is in{' '}
          <a className="underline decoration-stone-600 hover:text-stone-200" href={`${REPO_URL}/blob/main/BENCHMARKS.md`}>
            BENCHMARKS.md
          </a>
          .
        </p>
      </motion.div>

      <motion.div
        className="mb-10 p-4 bg-amber-400/5 border border-amber-400/20 rounded-sm flex gap-3"
        {...fade(0.1)}
      >
        <AlertCircle size={16} className="text-amber-400 shrink-0 mt-0.5" />
        <div className="text-sm text-stone-300">
          <span className="text-amber-300 font-medium">Where these come from · </span>
          Latency is measured on the live deployment, on {live.provenance.networks.sepolia_side} and{' '}
          {live.provenance.networks.neutron_side}, and on a local devnet, which shows the protocol&apos;s own delays.
          The protocol calls its Cosmos side Neutron on both. Gas per operation follows Sepolia&apos;s Osaka rules,
          checked against node receipts; the live campaign shows what Sepolia charges today.
        </div>
      </motion.div>

      <motion.div className="mb-16 grid gap-px overflow-hidden rounded-md border border-stone-800 bg-stone-800 sm:grid-cols-2 lg:grid-cols-5" {...fade(0.15)}>
        <Stat
          label="TO SEPOLIA, MEDIAN"
          value={secs(live.n2s.total.median)}
          note={`testnets · W = ${live.provenance.params.challenge_window_s} s · n = ${live.n2s.total.n}`}
          source={`${live.n2s.source}:total.median`}
        />
        <Stat
          label="FROM SEPOLIA, MEDIAN"
          value={`${(live.s2n.total.median / 60).toFixed(1)} min`}
          note={`testnets · mostly Ethereum finality · n = ${live.s2n.total.n}`}
          source={`${live.s2n.source}:total.median`}
        />
        <Stat
          label={`HEADER, ${small.n} VALIDATORS`}
          value={count(small.optimistic)}
          suffix="gas"
          note="submitHeader + finalize"
          source={`${sepolia.source}:validators[0].optimistic`}
        />
        <Stat
          label="CHECK EVERY SIGNATURE"
          value={sepolia.fullVerifyFitsUpTo === null ? null : `≤ ${sepolia.fullVerifyFitsUpTo}`}
          suffix="validators"
          note={`then over the ${count(sepolia.txGasCap)} gas cap per transaction`}
          source={`${sepolia.source}:fullVerifyFitsUpTo`}
        />
        <Stat
          label="SEPOLIA GAS PER TRANSFER"
          value={count(liveGas)}
          note="testnets · to Sepolia: header, finalize, execute"
          source={`${live.n2s.source}:receipts`}
        />
      </motion.div>

      {/* ── Latency ── */}
      <SectionLabel className="mb-6">Latency · public testnets</SectionLabel>
      <motion.div className="mb-16 space-y-8" {...fade(0.2)}>
        <TestnetDirection
          title={`${live.provenance.networks.neutron_side} → ${live.provenance.networks.sepolia_side}`}
          run={live.n2s}
          prov={live.provenance}
        />
        <TestnetDirection
          title={`${live.provenance.networks.sepolia_side} → ${live.provenance.networks.neutron_side}`}
          run={live.s2n}
          prov={live.provenance}
        />
        <p className="text-xs text-stone-500 max-w-3xl">
          From block timestamps. Transfers from Sepolia wait for Ethereum to finalize the lock, and neighbouring ones can
          share a finality update, so they are not independent samples.
        </p>
      </motion.div>

      <SectionLabel className="mb-6">Latency · Neutron → Sepolia, local devnet</SectionLabel>
      {runs.length === 0 ? (
        <p className="mb-16 text-stone-400">Not measured yet.</p>
      ) : (
        <motion.div className="mb-16 space-y-6" {...fade(0.2)}>
          <Card className="p-5 space-y-3">
            <div className="flex flex-wrap gap-x-6 gap-y-1 text-xs text-stone-400">
              {STAGES.map((s) => (
                <span key={s.key} className="flex items-center gap-2">
                  <span className={cn('h-2.5 w-2.5 rounded-sm', s.bar)} />
                  {s.label} <span className="text-stone-600">{s.note}</span>
                </span>
              ))}
            </div>
            {runs.map((r) => (
              <StageBar key={r.window} run={r} />
            ))}
            <p className="text-xs text-stone-500">
              Median of each stage, from block timestamps. Stage medians need not add up to the total&apos;s median.
            </p>
          </Card>
          {data.latency.model && (
            <p className="text-sm text-stone-300 flex items-start gap-2">
              <Clock size={15} className="mt-0.5 text-stone-500 shrink-0" />
              <span data-source="frontend/data/benchmarks.json:latency.model">
                Fitted over all {data.latency.model.samples} transfers: total ≈ {secs(data.latency.model.intercept)} +{' '}
                {data.latency.model.slope.toFixed(3)} × W. The challenge window adds its own length to every transfer;
                the rest is relaying and delivery.
              </span>
            </p>
          )}
          {runs.map((r) => (
            <div key={r.window}>
              <h3 className="mb-3 text-stone-200">
                Challenge window {r.window} s{' '}
                <span className="text-stone-500 text-sm">· {r.total.n} transfers, one at a time</span>
              </h3>
              <Table
                minWidth="min-w-[720px]"
                head={RUN_HEAD}
              >
                <SpreadRow name="Burn block → execute block" s={r.total} source={`${r.source}:total`} accent />
                {STAGES.map((s) => (
                  <SpreadRow key={s.key} name={`${s.label} (${s.note})`} s={r.stages[s.key]} source={`${r.source}:stages.${s.key}`} />
                ))}
                <SpreadRow name="Total minus the window" s={r.minusWindow} source={`${r.source}:minusWindow`} />
                <SpreadRow name="Wall clock, broadcast → recipient paid" s={r.wall} source={`${r.source}:wall`} />
              </Table>
              <Source file={r.source} prov={r.provenance} />
            </div>
          ))}
        </motion.div>
      )}

      {/* ── Optimistic vs full verification ── */}
      <SectionLabel className="mb-6">Optimistic headers vs checking every signature</SectionLabel>
      <motion.div className="mb-16 space-y-6" {...fade(0.25)}>
        <p className="text-stone-400 max-w-3xl">
          The light client on Sepolia checks a Neutron header&apos;s hashes and voting power when it is submitted, and
          lets anyone challenge any single Ed25519 signature during the window. Verifying every signature in one
          transaction instead grows with the validator count until it no longer fits in a transaction.
        </p>
        <Card className="p-4 sm:p-6">
          <GasCurve points={sepolia.validators} cap={sepolia.txGasCap} />
        </Card>
        <Table
          minWidth="min-w-[860px]"
          head={
            <>
              <Th>Validators</Th>
              <Th right>Optimistic: submit + finalize</Th>
              <Th right>One challenge</Th>
              <Th right>Check every signature</Th>
              <Th>Fits one transaction</Th>
            </>
          }
        >
          {sepolia.validators.map((v) => (
            <Row key={v.n}>
              <td className="px-5 py-3 font-mono text-stone-200">{v.n}</td>
              <Num source={`${sepolia.source}:validators.optimistic`}>{count(v.optimistic)}</Num>
              <Num source={`${sepolia.source}:validators.challengeValid`}>{count(v.challengeValid)}</Num>
              <Num source={`${sepolia.source}:validators.fullVerify`} className={v.fullVerifyFits ? '' : 'text-red-300'}>
                {count(v.fullVerify)}
              </Num>
              <td className={cn('px-5 py-3 font-mono text-xs', v.fullVerifyFits ? 'text-emerald-400' : 'text-red-400')}>
                {v.fullVerifyFits ? '✓ yes' : '✕ no'}
              </td>
            </Row>
          ))}
        </Table>
        <Source file={sepolia.source} prov={sepolia.provenance} />
      </motion.div>

      {/* ── Gas per operation ── */}
      <SectionLabel className="mb-6">Gas per operation</SectionLabel>
      <motion.div className="mb-16 grid gap-8 lg:grid-cols-2" {...fade(0.3)}>
        <div className="min-w-0">
          <h3 className="mb-3 text-stone-200">Sepolia</h3>
          <Table head={<><Th>Transaction</Th><Th>Sent by</Th><Th right>Gas</Th></>}>
            {sepolia.operations.map((o) => (
              <Row key={o.id}>
                <td className="px-5 py-3 text-stone-300">{o.label}</td>
                <td className="px-5 py-3 text-stone-500">{o.caller}</td>
                <Num source={`${sepolia.source}:operations.${o.id}`}>{count(o.gas)}</Num>
              </Row>
            ))}
            <Row>
              <td className="px-5 py-3 text-stone-300">challengeSignature of a forged signature (slashes)</td>
              <td className="px-5 py-3 text-stone-500">watcher</td>
              <Num source={`${sepolia.source}:challengeForged4`}>{count(sepolia.challengeForged4)}</Num>
            </Row>
          </Table>
          <Source file={sepolia.source} prov={sepolia.provenance} />
        </div>
        <div className="min-w-0">
          <h3 className="mb-3 text-stone-200">Neutron</h3>
          <Table head={<><Th>Transaction</Th><Th right>Gas</Th></>}>
            {neutron.operations.map((o) => (
              <Row key={o.id}>
                <td className="px-5 py-3 text-stone-300">eth-light-client · {o.label}</td>
                <Num source={`${neutron.source}:gas_used.${o.id}`}>{count(o.gas)}</Num>
              </Row>
            ))}
            {base && (
              <Row>
                <td className="px-5 py-3 text-stone-300">bridge-mint · Burn (median of {base.total.n})</td>
                <Num source={`${base.source}:receipts.burn`}>{count(base.gas.burn.median)}</Num>
              </Row>
            )}
          </Table>
          <Source file={neutron.source} prov={neutron.provenance} />
        </div>
      </motion.div>

      {/* ── Cost ── */}
      {cost && (
        <>
          <SectionLabel className="mb-6">Cost per transfer on Sepolia</SectionLabel>
          <motion.div className="mb-16" {...fade(0.35)}>
            <Table head={<><Th>Direction</Th><Th right>Sepolia gas</Th><Th right>Sepolia ETH</Th></>}>
              <Row>
                <td className="px-5 py-3 text-stone-300">Neutron → Sepolia (header, finalize, execute; one header per transfer)</td>
                <Num source={`${cost.neutronToSepolia.from}:gas`}>{count(cost.neutronToSepolia.sepoliaGas)}</Num>
                <Num source={`${cost.source}:priceWei.median`}>{cost.neutronToSepolia.sepoliaEth}</Num>
              </Row>
              <Row>
                <td className="px-5 py-3 text-stone-300">Sepolia → Neutron (approve, lock)</td>
                <Num source={`${cost.sepoliaToNeutron.from}:gas`}>{count(cost.sepoliaToNeutron.sepoliaGas)}</Num>
                <Num source={`${cost.source}:priceWei.median`}>{cost.sepoliaToNeutron.sepoliaEth}</Num>
              </Row>
            </Table>
            <p className="mt-3 text-xs text-stone-500" data-source={`${cost.source}:priceWei`}>
              At Sepolia&apos;s median price over blocks {count(cost.provenance.first_block)}–
              {count(cost.provenance.last_block)}: {count(cost.priceWei.median)} wei per gas. Sepolia ETH has no market
              value, so no USD figure is given. A header can carry many transfers; one per transfer is the upper bound.
              These are Osaka-rule figures from the devnet; on the live deployment, the first row takes a median of{' '}
              <span data-source={`${live.n2s.source}:receipts`}>{count(liveGas)}</span> gas.
            </p>
            <Source file={cost.source} prov={cost.provenance} />
          </motion.div>
        </>
      )}

      {/* ── Other systems ── */}
      <div id="other-systems" className="scroll-mt-6">
        <SectionLabel className="mb-6">Beside other systems&apos; published figures</SectionLabel>
      </div>
      <motion.div className="mb-16 space-y-6" {...fade(0.4)}>
        <p className="text-stone-400 max-w-3xl">
          We measured only Tessera. The other figures are the ones each team published, on other chains, dates and
          settings. They show whether our measurements are plausible and what each design gives up. They are not a ranking.
        </p>
        <Table minWidth="min-w-[760px]" head={<><Th>System</Th><Th>Figure</Th><Th>Basis</Th></>}>
          {data.published.topics.map((t) => (
            <Fragment key={t.id}>
              <tr className="border-b border-stone-800/60 bg-stone-950/40">
                <th scope="colgroup" colSpan={3} className="px-5 pt-5 pb-3 text-left font-normal">
                  <span className="text-stone-100">{t.topic}</span>
                  <span className="mt-1 block max-w-3xl text-xs leading-relaxed text-stone-400">{t.reading}</span>
                </th>
              </tr>
              <Row accent>
                <td className="px-5 py-3 text-stone-100">Tessera</td>
                <td className="px-5 py-3 font-mono text-stone-200" data-source={t.ours.source}>{t.ours.value}</td>
                <td className="px-5 py-3 text-stone-400">measured here</td>
              </Row>
              {t.others.map((o) => (
                <Row key={o.system}>
                  <td className="px-5 py-3">
                    <a className="text-stone-300 underline decoration-stone-700 hover:text-stone-100" href={o.url} rel="noopener">
                      {o.system}
                    </a>
                  </td>
                  <td className="px-5 py-3 font-mono text-stone-300" data-source={data.published.source}>{o.value}</td>
                  <td className="px-5 py-3 text-stone-400">{o.basis} by them</td>
                </Row>
              ))}
            </Fragment>
          ))}
        </Table>
        <p className="font-mono text-[11px] text-stone-500 break-all">
          <a className="underline decoration-stone-700 hover:text-stone-300" href={`${REPO_URL}/blob/main/${data.published.source}`}>
            {data.published.source}
          </a>{' '}
          · with the sentence each was taken from · pages read {data.published.readAt}
        </p>
      </motion.div>

      {/* ── Analysis ── */}
      <SectionLabel className="mb-10">Analysis</SectionLabel>
      <div className="space-y-14">
        <BoldSection
          number="01"
          title="Not measured yet"
          color="amber"
          icon={AlertCircle}
          items={data.notMeasured.map((m) => (
            <span key={m.what}>
              {m.what}
              <span className="block text-stone-500">{m.why}</span>
            </span>
          ))}
        />
        <BoldSection
          number="02"
          title="Production risks"
          color="red"
          icon={AlertTriangle}
          items={[
            'Safety needs one honest watcher online and able to land a challenge within every window',
            'A longer window gives watchers more margin and every transfer the same extra delay',
            'Bonds must grow with the value a forged header could release',
            'Both light clients start from checkpoints chosen at deployment',
          ]}
        />
        <BoldSection
          number="03"
          title="Future work"
          color="emerald"
          icon={ArrowUpRight}
          items={[
            'Latency with many transfers in flight',
            'Execute cost by ICS23 proof depth',
            'Batch fraud proofs and zero-knowledge verification as alternatives',
          ]}
        />
      </div>
    </div>
  );
}

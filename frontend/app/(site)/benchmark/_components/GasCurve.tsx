import type { BenchmarkSummary } from '@/lib/benchmarks';
import { count } from '@/lib/client/format';

type Point = BenchmarkSummary['gas']['sepolia']['validators'][number];

const W = 720;
const H = 340;
const PAD = { l: 64, r: 128, t: 20, b: 44 };

function ticks(top: number): number[] {
  const raw = top / 5;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? raw;
  return Array.from({ length: Math.ceil(top / step) + 1 }, (_, i) => i * step);
}

/**
 * Gas per header against the validator count: checking every signature in one transaction
 * against the optimistic client (submit + finalize), with the per-transaction cap. Drawn
 * from the measured points only, joined by straight lines.
 */
export default function GasCurve({ points, cap }: { points: Point[]; cap: number }) {
  if (points.length < 2) return null;
  const xmax = Math.max(...points.map((p) => p.n));
  const ys = ticks(Math.max(...points.map((p) => p.fullVerify)));
  const ymax = ys[ys.length - 1];
  const x = (n: number) => PAD.l + ((W - PAD.l - PAD.r) * n) / xmax;
  const y = (g: number) => H - PAD.b - ((H - PAD.t - PAD.b) * g) / ymax;
  const series = [
    { key: 'fullVerify' as const, label: 'check every signature', cls: 'text-amber-400' },
    { key: 'optimistic' as const, label: 'optimistic', cls: 'text-emerald-400' },
  ];
  const last = points[points.length - 1];
  // Axis labels for the measured counts, skipping any that would touch the one before.
  const labelled = points.reduce<number[]>((acc, p) => {
    const prev = acc[acc.length - 1];
    return prev === undefined || x(p.n) - x(prev) >= 28 ? [...acc, p.n] : acc;
  }, []);

  return (
    <svg
      viewBox={`0 0 ${W} ${H}`}
      className="w-full h-auto"
      role="img"
      aria-label="Gas per header by validator count, from the table below"
    >
      {ys.map((t) => (
        <g key={t}>
          <line x1={PAD.l} x2={W - PAD.r} y1={y(t)} y2={y(t)} className="stroke-stone-800" />
          <text x={PAD.l - 8} y={y(t) + 4} textAnchor="end" className="fill-stone-500 font-mono text-[11px]">
            {t / 1e6}M
          </text>
        </g>
      ))}
      {labelled.map((n) => (
        <text key={n} x={x(n)} y={H - PAD.b + 18} textAnchor="middle" className="fill-stone-500 font-mono text-[11px]">
          {n}
        </text>
      ))}
      <text x={(PAD.l + W - PAD.r) / 2} y={H - 6} textAnchor="middle" className="fill-stone-500 text-[12px]">
        validators in the commit
      </text>
      <line x1={PAD.l} x2={W - PAD.r} y1={y(cap)} y2={y(cap)} strokeDasharray="5 4" className="stroke-red-400" />
      <text x={W - PAD.r + 8} y={y(cap) + 4} className="fill-red-400 font-mono text-[11px]">
        {count(cap)} cap
      </text>
      {series.map((s) => (
        <g key={s.key} className={s.cls}>
          <polyline
            points={points.map((p) => `${x(p.n)},${y(p[s.key])}`).join(' ')}
            fill="none"
            stroke="currentColor"
            strokeWidth={2}
          />
          {points.map((p) => (
            <circle key={p.n} cx={x(p.n)} cy={y(p[s.key])} r={3} fill="currentColor">
              <title>{`${p.n} validators: ${count(p[s.key])} gas`}</title>
            </circle>
          ))}
          <text x={x(last.n) + 8} y={y(last[s.key]) + 4} fill="currentColor" className="font-mono text-[11px]">
            {s.label}
          </text>
        </g>
      ))}
    </svg>
  );
}

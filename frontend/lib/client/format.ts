import { formatUnits } from 'viem';

// Display formatting. Every function takes the exact value (wei as a decimal string, ISO
// time) and only shortens how it is written; none of them invents a value.

/** Wei (decimal string or bigint) as ETH with at most `digits` decimals, trailing zeros cut. */
export function eth(wei: string | bigint, digits = 4): string {
  return `${trimDecimals(formatUnits(BigInt(wei), 18), digits)} ETH`;
}

/** A token amount in base units as a decimal with at most `digits` decimals. */
export function units(value: string | bigint, decimals: number, digits = 2): string {
  return trimDecimals(formatUnits(BigInt(value), decimals), digits);
}

function trimDecimals(s: string, digits: number): string {
  const [int, frac = ''] = s.split('.');
  const cut = frac.slice(0, digits).replace(/0+$/, '');
  const grouped = int.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  if (cut) return `${grouped}.${cut}`;
  // A non-zero amount too small for `digits` decimals is not shown as 0.
  return /[1-9]/.test(frac) && int === '0' ? `< 0.${'0'.repeat(digits - 1)}1` : grouped;
}

export function count(n: number): string {
  return n.toLocaleString('en-US');
}

/** 0x1234…abcd */
export function short(hex: string, head = 6, tail = 4): string {
  return hex.length <= head + tail + 1 ? hex : `${hex.slice(0, head)}…${hex.slice(-tail)}`;
}

/** A duration in seconds as "45 s", "2 min", "1 h 5 min", "3 d". */
export function duration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  if (s < 3600) {
    const m = Math.floor(s / 60);
    const r = s % 60;
    return r && m < 10 ? `${m} min ${r} s` : `${m} min`;
  }
  if (s < 86_400) {
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    return m ? `${h} h ${m} min` : `${h} h`;
  }
  const d = Math.floor(s / 86_400);
  const h = Math.floor((s % 86_400) / 3600);
  return h ? `${d} d ${h} h` : `${d} d`;
}

/** "18 s ago" for a past time, from `nowMs`. */
export function ago(iso: string | number, nowMs: number): string {
  const t = typeof iso === 'number' ? iso : Date.parse(iso);
  const s = (nowMs - t) / 1000;
  return s < 1 ? 'just now' : `${duration(s)} ago`;
}

/** m:ss until a deadline, or null once it has passed. */
export function countdown(deadlineIso: string, nowMs: number): string | null {
  const s = Math.ceil((Date.parse(deadlineIso) - nowMs) / 1000);
  if (s <= 0) return null;
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

/** UTC time of day, so every visitor sees the same clock as the chain. */
export function clock(iso: string): string {
  return `${new Date(iso).toISOString().slice(11, 19)} UTC`;
}

export function dateTime(iso: string): string {
  const d = new Date(iso).toISOString();
  return `${d.slice(0, 10)} ${d.slice(11, 19)} UTC`;
}

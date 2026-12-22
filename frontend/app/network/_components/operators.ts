'use client';

import { useLive } from '@/lib/client/live';
import type { RelayersResponse, RelayerSummary } from '@/lib/client/types';

/** Online relayers' operator names by lower-case address, for labelling submitters. */
export function useRelayers(everyMs = 15_000) {
  const live = useLive<RelayersResponse>('/api/v1/network/relayers?limit=100', everyMs);
  const byAddress = new Map<string, RelayerSummary>();
  for (const r of live.data?.relayers ?? []) byAddress.set(r.evmAddress.toLowerCase(), r);
  return { live, byAddress };
}

export function operatorName(byAddress: Map<string, RelayerSummary>, addr: string | null): string | null {
  return addr ? (byAddress.get(addr.toLowerCase())?.operator ?? null) : null;
}

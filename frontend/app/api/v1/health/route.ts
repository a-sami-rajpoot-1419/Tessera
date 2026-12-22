import { query } from '@/lib/server/db';
import { deployment } from '@/lib/server/deployment';
import { json, route } from '@/lib/server/http';
import { chainHeads } from '@/lib/server/network';

// Readiness of each dependency, for uptime checks. 503 when any is down; the body says which.
export const GET = route('health', async (_req, _ctx, ref) => {
  const [manifest, index, chains] = await Promise.allSettled([
    deployment(),
    query<{ ok: number }>((db) => db`select 1 as ok`),
    deployment().then(chainHeads),
  ]);
  const status = {
    deployment: manifest.status === 'fulfilled' ? 'ok' : 'down',
    index: index.status === 'fulfilled' ? 'ok' : 'down',
    chains: chains.status === 'fulfilled' ? 'ok' : 'down',
  };
  const ok = Object.values(status).every((s) => s === 'ok');
  return json({ ok, ...status }, { status: ok ? 200 : 503, ref });
});

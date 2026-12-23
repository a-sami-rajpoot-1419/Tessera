import { deployment } from '@/lib/server/deployment';
import { CACHE, json, route } from '@/lib/server/http';

// The public manifest: chain settings and contract addresses, as operators give it to the
// relayer. Nothing in it is secret: its only endpoints are the chain's public ones for
// wallets, never this server's own.
export const GET = route('protocol.deployment', async (_req, _ctx, ref) =>
  json(await deployment(), { ref, cache: CACHE.static }),
);

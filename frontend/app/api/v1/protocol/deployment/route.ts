import { deployment } from '@/lib/server/deployment';
import { CACHE, json, route } from '@/lib/server/http';

// The public manifest: chain IDs and contract addresses the browser needs for wallet
// transactions. Nothing in it is secret; RPC endpoints are not part of it.
export const GET = route('protocol.deployment', async (_req, _ctx, ref) =>
  json(await deployment(), { ref, cache: CACHE.static }),
);

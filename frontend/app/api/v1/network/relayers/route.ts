import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { relayerList } from '@/lib/server/network';

export const GET = route('network.relayers', async (req, _ctx, ref) => {
  const limit = limitParam(new URL(req.url), 50, 100);
  return json({ relayers: await relayerList(limit) }, { ref, cache: CACHE.slow });
});

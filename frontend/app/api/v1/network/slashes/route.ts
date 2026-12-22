import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { slashList } from '@/lib/server/network';

export const GET = route('network.slashes', async (req, _ctx, ref) => {
  const limit = limitParam(new URL(req.url), 50, 200);
  return json({ source: 'index', slashes: await slashList(limit) }, { ref, cache: CACHE.live });
});

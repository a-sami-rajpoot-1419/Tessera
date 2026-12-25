import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { slashList } from '@/lib/server/network';
import { offsetParam } from '@/lib/server/paging';

export const GET = route('network.slashes', async (req, _ctx, ref) => {
  const url = new URL(req.url);
  const page = { limit: limitParam(url, 50, 200), offset: offsetParam(url) };
  return json(await slashList(page), { ref, cache: CACHE.live });
});

import { CACHE, json, route } from '@/lib/server/http';
import { networkOverview } from '@/lib/server/network';

export const GET = route('network.overview', async (_req, _ctx, ref) =>
  json(await networkOverview(), { ref, cache: CACHE.live }),
);

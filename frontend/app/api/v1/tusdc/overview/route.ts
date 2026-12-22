import { CACHE, json, route } from '@/lib/server/http';
import { tusdcOverview } from '@/lib/server/tusdc';

export const GET = route('tusdc.overview', async (_req, _ctx, ref) =>
  json(await tusdcOverview(), { ref, cache: CACHE.live }),
);

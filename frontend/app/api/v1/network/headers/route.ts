import { ApiError } from '@/lib/server/errors';
import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { HEADER_STATUSES, headerList } from '@/lib/server/network';
import { offsetParam } from '@/lib/server/paging';

type Status = (typeof HEADER_STATUSES)[number];

export const GET = route('network.headers', async (req, _ctx, ref) => {
  const url = new URL(req.url);
  const raw = url.searchParams.get('status');
  if (raw !== null && !(HEADER_STATUSES as readonly string[]).includes(raw)) {
    throw new ApiError('BAD_REQUEST', `status must be one of ${HEADER_STATUSES.join(', ')}.`);
  }
  const page = { limit: limitParam(url, 50, 200), offset: offsetParam(url) };
  return json(await headerList(raw as Status | null, page), { ref, cache: CACHE.live });
});

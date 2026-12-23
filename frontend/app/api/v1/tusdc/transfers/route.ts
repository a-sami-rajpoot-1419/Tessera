import { ApiError } from '@/lib/server/errors';
import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { transfersOf } from '@/lib/server/tusdc';

export const GET = route('tusdc.transfers', async (req, _ctx, ref) => {
  const url = new URL(req.url);
  const account = url.searchParams.get('account');
  if (!account) throw new ApiError('BAD_REQUEST', 'Give an account: a 0x EVM address or an address on the Cosmos chain.');
  const limit = limitParam(url, 50, 200);
  return json({ transfers: await transfersOf(account, limit) }, { ref, cache: CACHE.live });
});

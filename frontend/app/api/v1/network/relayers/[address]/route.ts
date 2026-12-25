import { getAddress, isAddress } from 'viem';
import { ApiError } from '@/lib/server/errors';
import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { relayerDetail } from '@/lib/server/network';
import { offsetParam } from '@/lib/server/paging';

type Ctx = { params: Promise<{ address: string }> };

export const GET = route<Ctx>('network.relayer', async (req, ctx, ref) => {
  const { address } = await ctx.params;
  if (!isAddress(address, { strict: false })) throw new ApiError('BAD_REQUEST', 'A relayer is named by its 0x Sepolia address.');
  const url = new URL(req.url);
  const page = { limit: limitParam(url, 50, 200), offset: offsetParam(url) };
  return json(await relayerDetail(getAddress(address), page), { ref, cache: CACHE.live });
});

import { getAddress, isAddress } from 'viem';
import { ApiError } from '@/lib/server/errors';
import { CACHE, json, limitParam, route } from '@/lib/server/http';
import { relayerDetail } from '@/lib/server/network';

type Ctx = { params: Promise<{ address: string }> };

export const GET = route<Ctx>('network.relayer', async (req, ctx, ref) => {
  const { address } = await ctx.params;
  if (!isAddress(address, { strict: false })) throw new ApiError('BAD_REQUEST', 'A relayer is named by its 0x Sepolia address.');
  const limit = limitParam(new URL(req.url), 50, 200);
  return json(await relayerDetail(getAddress(address), limit), { ref, cache: CACHE.live });
});

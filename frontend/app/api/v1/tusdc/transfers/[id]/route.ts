import { CACHE, json, route } from '@/lib/server/http';
import { transferById } from '@/lib/server/tusdc';

type Ctx = { params: Promise<{ id: string }> };

export const GET = route<Ctx>('tusdc.transfer', async (_req, ctx, ref) => {
  const { id } = await ctx.params;
  return json(await transferById(id), { ref, cache: CACHE.live });
});

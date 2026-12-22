import { deliveryFor } from '@/lib/server/deliver';
import { json, route } from '@/lib/server/http';

type Ctx = { params: Promise<{ id: string }> };

// Built from the newest finalized header each time; never cached, since the light client
// and the transfer move on.
export const GET = route<Ctx>('tusdc.delivery', async (_req, ctx, ref) => {
  const { id } = await ctx.params;
  return json(await deliveryFor(id), { ref });
});

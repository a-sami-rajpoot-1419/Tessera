import { deployment } from '@/lib/server/deployment';
import { json, route } from '@/lib/server/http';
import { burnStatus } from '@/lib/server/neutron-tx';

type Ctx = { params: Promise<{ hash: string }> };

export const GET = route<Ctx>('tusdc.neutron.tx', async (_req, ctx, ref) => {
  const { hash } = await ctx.params;
  const dep = await deployment();
  return json(await burnStatus(hash, dep.neutron.contracts.outbox), { ref });
});

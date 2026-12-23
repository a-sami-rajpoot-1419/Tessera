import { deployment } from '@/lib/server/deployment';
import { json, route } from '@/lib/server/http';
import { neutronAccount } from '@/lib/server/neutron-tx';
import { wrappedDenom } from '@/lib/server/tusdc';

type Ctx = { params: Promise<{ address: string }> };

// The sequence changes with every transaction the account signs, so this is not cached.
export const GET = route<Ctx>('tusdc.neutron.account', async (_req, ctx, ref) => {
  const { address } = await ctx.params;
  const { chain } = (await deployment()).neutron;
  return json(await neutronAccount(address, await wrappedDenom(), chain), { ref });
});

import { json, route } from '@/lib/server/http';
import { sepoliaAccount } from '@/lib/server/tusdc';

type Ctx = { params: Promise<{ address: string }> };

// Balances and the allowance change with the visitor's own transactions, so this is not cached.
export const GET = route<Ctx>('tusdc.sepolia.account', async (_req, ctx, ref) => {
  const { address } = await ctx.params;
  return json(await sepoliaAccount(address), { ref });
});

import { deployment } from '@/lib/server/deployment';
import { ApiError } from '@/lib/server/errors';
import { json, readJson, route } from '@/lib/server/http';
import { broadcastBurn, MAX_TX_BYTES } from '@/lib/server/neutron-tx';
import { wrappedDenom } from '@/lib/server/tusdc';

// Body: {"tx": "<base64 TxRaw>"}. Only a Burn on this deployment's BridgeMint is accepted.
export const POST = route('tusdc.neutron.broadcast', async (req, _ctx, ref) => {
  const body = (await readJson(req, MAX_TX_BYTES * 2)) as { tx?: unknown } | null;
  if (!body || typeof body !== 'object') throw new ApiError('BAD_REQUEST', 'Send {"tx": "<base64>"}.');
  const { neutron } = await deployment();
  return json(await broadcastBurn(body.tx, neutron.contracts.bridge_mint, await wrappedDenom(), neutron.chain), { status: 202, ref });
});

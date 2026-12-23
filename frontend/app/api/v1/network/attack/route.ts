import { z } from 'zod';
import { attackState, requestAttack } from '@/lib/server/attack';
import { ApiError } from '@/lib/server/errors';
import { json, readJson, route } from '@/lib/server/http';
import { log } from '@/lib/server/log';

// Turnstile tokens are at most 2048 characters.
const MAX_BODY_BYTES = 4096;
const body = z.strictObject({ token: z.string().min(1).max(2048) });

export const GET = route('network.attack', async (_req, _ctx, ref) => json(await attackState(), { ref }));

export const POST = route('network.attack.request', async (req, _ctx, ref) => {
  const parsed = body.safeParse(await readJson(req, MAX_BODY_BYTES));
  if (!parsed.success) throw new ApiError('BAD_REQUEST', 'Send the human check’s token as {"token": "…"}.');
  await requestAttack(parsed.data.token);
  log.info('forged header requested', { ref });
  return json({ queued: true }, { status: 202, ref });
});

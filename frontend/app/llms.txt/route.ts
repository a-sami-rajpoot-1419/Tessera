import { llmsTxt, textResponse } from '@/lib/server/agent-docs';
import { serverEnv } from '@/lib/server/env';

export const dynamic = 'force-dynamic';

export function GET() {
  return textResponse(llmsTxt(serverEnv().siteUrl ?? ''), 'text/plain');
}

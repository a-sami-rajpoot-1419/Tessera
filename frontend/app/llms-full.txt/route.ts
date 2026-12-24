import { llmsFullTxt, textResponse } from '@/lib/server/agent-docs';
import { serverEnv } from '@/lib/server/env';

export const dynamic = 'force-dynamic';

export function GET() {
  return textResponse(llmsFullTxt(serverEnv().siteUrl ?? ''), 'text/plain');
}

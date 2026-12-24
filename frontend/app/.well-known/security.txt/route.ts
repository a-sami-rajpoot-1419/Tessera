import { REPO_URL } from '@/lib/client/links';
import { textResponse } from '@/lib/server/agent-docs';
import { serverEnv } from '@/lib/server/env';

export const dynamic = 'force-dynamic';

// RFC 9116 asks for an expiry less than a year away, so a file nobody maintains stops being
// trusted. Here it holds for as long as the site is served.
const VALID_DAYS = 90;

export function GET() {
  const { siteUrl } = serverEnv();
  const expires = new Date(Date.now() + VALID_DAYS * 86_400_000).toISOString();
  return textResponse(
    [
      `Contact: ${REPO_URL}/security/advisories/new`,
      `Expires: ${expires}`,
      'Preferred-Languages: en',
      ...(siteUrl ? [`Canonical: ${siteUrl}/.well-known/security.txt`] : []),
      `Policy: ${REPO_URL}/blob/main/SECURITY.md`,
      '',
    ].join('\n'),
    'text/plain',
  );
}

import { docHref } from '@/lib/client/doc-links';
import { findDoc } from '@/lib/docs';
import { markdown, textResponse } from '@/lib/server/agent-docs';
import { serverEnv } from '@/lib/server/env';

// Served at /docs/<page>.md (next.config.ts).
export const dynamic = 'force-dynamic';

export async function GET(_: Request, { params }: { params: Promise<{ slug: string }> }) {
  const doc = findDoc((await params).slug);
  if (!doc) return new Response('Not found\n', { status: 404 });
  const site = serverEnv().siteUrl ?? '';
  // Search engines should list the page, not this copy of it.
  return textResponse(markdown(doc, site), 'text/markdown', { link: `<${site}${docHref(doc.slug)}>; rel="canonical"` });
}

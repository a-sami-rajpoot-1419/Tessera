import type { MetadataRoute } from 'next';
import { serverEnv } from '@/lib/server/env';
import { CRAWLERS, indexable } from '@/lib/server/seo';

// Read per request: the address is configuration, not part of the build.
export const dynamic = 'force-dynamic';

export default function robots(): MetadataRoute.Robots {
  const env = serverEnv();
  if (!indexable(env)) return { rules: { userAgent: '*', disallow: '/' } };
  return {
    // /api reads the chains and the index on every call, so crawlers are kept off it.
    rules: { userAgent: ['*', ...CRAWLERS], allow: '/', disallow: '/api/' },
    sitemap: `${env.siteUrl}/sitemap.xml`,
  };
}

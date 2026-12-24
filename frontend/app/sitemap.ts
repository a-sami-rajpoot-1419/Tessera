import type { MetadataRoute } from 'next';
import { docHref } from '@/lib/client/doc-links';
import { docPages } from '@/lib/docs';
import { serverEnv } from '@/lib/server/env';
import { SITE_PATHS, canonicalUrl } from '@/lib/server/seo';

export const dynamic = 'force-dynamic';

export default function sitemap(): MetadataRoute.Sitemap {
  const env = serverEnv();
  return [...SITE_PATHS, ...docPages.map((p) => docHref(p.slug))].flatMap((path) => {
    const url = canonicalUrl(env, path);
    return url ? [{ url }] : [];
  });
}

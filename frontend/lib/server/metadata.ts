import 'server-only';
import { headers } from 'next/headers';
import { CANONICAL_HEADER } from './seo';

/** This page's public address. A page that sets its own `alternates` must include it. */
export async function canonical(): Promise<string | undefined> {
  return (await headers()).get(CANONICAL_HEADER) ?? undefined;
}

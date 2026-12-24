import { NextResponse, type NextRequest } from 'next/server';
import { ConfigError, serverEnv, type ServerEnv } from '@/lib/server/env';
import { ApiError } from '@/lib/server/errors';
import { log } from '@/lib/server/log';
import { CANONICAL_HEADER, canonicalUrl } from '@/lib/server/seo';
import { clientAddress, hit, limitClass, limitHeaders } from '@/lib/server/ratelimit';

// Runs before every request (Next.js 16 proxy, Node.js runtime):
//   1. a request ID, passed to the route and returned to the client;
//   2. host routing: the network console and the tUSDC app each have their own host, with
//      /network and /tusdc on any host as the fallback;
//   3. a shared rate limit on /api/v1;
//   4. security headers, with a per-request CSP nonce for pages.

const APPS = ['network', 'tusdc'] as const;

/** Files for crawlers and link previews, the same on every host. */
const SITE_FILES = /^\/(robots\.txt|sitemap\.xml|llms(-full)?\.txt|icon\.svg|manifest\.webmanifest|\.well-known\/security\.txt|(apple-icon|opengraph-image)[^/]*)$/;

function envOrNull(): ServerEnv | null {
  try {
    return serverEnv();
  } catch (err) {
    // instrumentation.ts stops a misconfigured server at start; this only guards dev reloads.
    if (err instanceof ConfigError) return null;
    throw err;
  }
}

/** The app a host serves, if it is one of the configured app hosts. */
function appForHost(host: string | null, env: ServerEnv | null): (typeof APPS)[number] | null {
  if (!host || !env) return null;
  const h = host.toLowerCase();
  if (env.hosts.network && h === env.hosts.network) return 'network';
  if (env.hosts.tusdc && h === env.hosts.tusdc) return 'tusdc';
  return null;
}

function pageCsp(nonce: string, dev: boolean, https: boolean, turnstile: boolean): string {
  return [
    `default-src 'self'`,
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${dev ? ` 'unsafe-eval'` : ''}`,
    // React renders style attributes and the animations set them; scripts stay nonce-only.
    `style-src 'self' 'unsafe-inline'`,
    `img-src 'self' data: blob:`,
    `font-src 'self'`,
    // The browser reads through this site's /api; wallets inject their own providers.
    `connect-src 'self'${dev ? ' ws:' : ''}`,
    // Turnstile's widget, on the attack page. Its script is loaded by one of ours, which
    // 'strict-dynamic' allows.
    `frame-src ${turnstile ? 'https://challenges.cloudflare.com' : `'none'`}`,
    `object-src 'none'`,
    `base-uri 'self'`,
    `form-action 'self'`,
    `frame-ancestors 'none'`,
    ...(https ? ['upgrade-insecure-requests'] : []),
  ].join('; ');
}

const API_CSP = `default-src 'none'; frame-ancestors 'none'`;

function securityHeaders(res: NextResponse, csp: string, https: boolean, path: string | null = null) {
  res.headers.set('content-security-policy', csp);
  res.headers.set('x-content-type-options', 'nosniff');
  res.headers.set('x-frame-options', 'DENY'); // nosemgrep: javascript.express.security.x-frame-options-misconfiguration.x-frame-options-misconfiguration -- a constant, not user input
  res.headers.set('referrer-policy', 'strict-origin-when-cross-origin');
  res.headers.set('permissions-policy', 'camera=(), microphone=(), geolocation=(), payment=()');
  res.headers.set('cross-origin-opener-policy', 'same-origin');
  // Link previews and search results may show the site's own images; nothing else is for others.
  res.headers.set('cross-origin-resource-policy', path !== null && SITE_FILES.test(path) ? 'cross-origin' : 'same-origin');
  if (https) res.headers.set('strict-transport-security', 'max-age=63072000; includeSubDomains');
}

export async function proxy(req: NextRequest) {
  const ref = crypto.randomUUID();
  const env = envOrNull();
  const dev = process.env.NODE_ENV === 'development';
  const https = env?.env === 'testnet';
  const path = req.nextUrl.pathname;
  const headers = new Headers(req.headers);
  headers.set('x-request-id', ref);

  if (path.startsWith('/api/')) {
    let verdict = null;
    if (env && path.startsWith('/api/v1/')) {
      verdict = await hit(limitClass(req.method, req.nextUrl.pathname), clientAddress(req.headers, env));
      if (verdict && !verdict.allowed) {
        const e = new ApiError('RATE_LIMITED', 'Too many requests. Wait a moment and try again.');
        const res = NextResponse.json(e.body(ref), { status: e.status, headers: limitHeaders(verdict) });
        res.headers.set('x-request-id', ref);
        res.headers.set('cache-control', 'no-store');
        securityHeaders(res, API_CSP, https);
        log.info('rate limited', { ref, path, cls: limitClass(req.method, path) });
        return res;
      }
    }
    const res = NextResponse.next({ request: { headers } });
    if (verdict) for (const [k, v] of Object.entries(limitHeaders(verdict))) res.headers.set(k, v);
    res.headers.set('x-request-id', ref);
    securityHeaders(res, API_CSP, https);
    return res;
  }

  const nonce = Buffer.from(crypto.randomUUID()).toString('base64');
  const csp = pageCsp(nonce, dev, https, !!env?.turnstile);
  headers.set('x-nonce', nonce);
  headers.set('content-security-policy', csp);

  // An app host serves its app at its root: network.example/relayers -> /network/relayers.
  const app = appForHost(req.headers.get('host'), env);
  const own = app && !SITE_FILES.test(path) && !APPS.some((a) => path === `/${a}` || path.startsWith(`/${a}/`));
  const served = own ? `/${app}${path === '/' ? '' : path}` : path;
  const canonical = env && canonicalUrl(env, served);
  if (canonical) headers.set(CANONICAL_HEADER, canonical);
  else headers.delete(CANONICAL_HEADER);
  let res: NextResponse;
  if (own) {
    const url = req.nextUrl.clone();
    url.pathname = served;
    res = NextResponse.rewrite(url, { request: { headers } });
  } else {
    res = NextResponse.next({ request: { headers } });
  }
  res.headers.set('x-request-id', ref);
  securityHeaders(res, csp, https, path);
  return res;
}

export const config = {
  // No exception for link prefetches: any client can send a prefetch header, and would skip
  // the rate limit with it.
  matcher: ['/((?!_next/static|_next/image|favicon.ico).*)'],
};

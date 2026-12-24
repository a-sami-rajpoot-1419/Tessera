import type { NextConfig } from 'next';
import path from 'path';

const nextConfig: NextConfig = {
  // For the container (Dockerfile): only the modules actually imported, with a server.js.
  output: 'standalone',
  poweredByHeader: false,
  turbopack: {
    root: path.resolve(__dirname),
  },
  // Each documentation page as Markdown, for AI agents and other tools: /docs/<page>.md.
  async rewrites() {
    return [
      { source: '/docs.md', destination: '/docs-md/overview' },
      { source: '/docs/:slug([a-z0-9-]+).md', destination: '/docs-md/:slug' },
    ];
  },
  // Pages and /api get their security headers, CSP included, from proxy.ts. Static assets
  // bypass the proxy and need only these.
  async headers() {
    return [
      {
        source: '/_next/static/:path*',
        headers: [
          { key: 'X-Content-Type-Options', value: 'nosniff' },
          { key: 'Cross-Origin-Resource-Policy', value: 'same-origin' },
        ],
      },
    ];
  },
};

export default nextConfig;

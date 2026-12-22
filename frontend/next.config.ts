import type { NextConfig } from 'next';
import path from 'path';

const nextConfig: NextConfig = {
  // Standalone bundles only the modules actually imported into a server.js
  // entrypoint at .next/standalone/server.js — used by the Railway Dockerfile.
  output: 'standalone',
  turbopack: {
    root: path.resolve(__dirname),
  },
  // Allow images from any hostname for testnet explorers
  images: {
    remotePatterns: [
      { protocol: 'https', hostname: 'sepolia.etherscan.io' },
      { protocol: 'https', hostname: 'neutron.celat.one' },
    ],
  },
  // Pages and /api get their security headers, CSP included, from proxy.ts. Static assets
  // bypass the proxy and need only these.
  async headers() {
    return [
      {
        source: '/_next/static/:path*',
        headers: [{ key: 'X-Content-Type-Options', value: 'nosniff' }],
      },
    ];
  },
};

export default nextConfig;

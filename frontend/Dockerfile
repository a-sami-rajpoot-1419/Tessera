# Multi-stage build for the Tessera Next.js frontend.
# Uses Next.js standalone output for a small final image (~150 MB).

# ─── 0. Base: Node and the exact pnpm the project names ───────────────────────
FROM node:26-alpine AS base

WORKDIR /app

# Node 25+ ships without corepack, so pnpm is installed with npm. PNPM_VERSION must equal
# package.json's packageManager field (CI reads that field): the build stops if they differ.
ARG PNPM_VERSION=12.30.1
COPY package.json ./
RUN test "$(node -p "require('./package.json').packageManager")" = "pnpm@${PNPM_VERSION}" \
 && npm install -g "pnpm@${PNPM_VERSION}"

# ─── 1. Install deps ──────────────────────────────────────────────────────────
FROM base AS deps

# pnpm-workspace.yaml carries the install policy (release age, build scripts, overrides).
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile

# ─── 2. Build ─────────────────────────────────────────────────────────────────
FROM base AS builder

COPY --from=deps /app/node_modules ./node_modules
COPY . .

# Next.js bakes NEXT_PUBLIC_* values into the client bundle at build time, so each is a
# build argument. Only the benchmark page's public Supabase values are; everything else
# is read by the server at request time.
ARG NEXT_PUBLIC_SUPABASE_URL
ARG NEXT_PUBLIC_SUPABASE_ANON_KEY
ENV NEXT_PUBLIC_SUPABASE_URL=$NEXT_PUBLIC_SUPABASE_URL \
    NEXT_PUBLIC_SUPABASE_ANON_KEY=$NEXT_PUBLIC_SUPABASE_ANON_KEY

RUN pnpm build

# ─── 3. Runtime ───────────────────────────────────────────────────────────────
FROM node:26-alpine AS runner

WORKDIR /app

ENV NODE_ENV=production
# Listen on every interface (Railway requires 0.0.0.0).
ENV HOSTNAME=0.0.0.0
# PORT is provided by Railway; default to 3000 for local docker run.
ENV PORT=3000

# Standalone output bundles only the modules actually imported. The server runs as the
# image's unprivileged `node` user (1000:1000) and cannot write its own code.
COPY --from=builder /app/.next/standalone ./
COPY --from=builder /app/.next/static ./.next/static
COPY --from=builder /app/public ./public
# The one directory it writes: Next.js's image-optimisation cache.
RUN mkdir -p .next/cache && chown 1000:1000 .next/cache
USER 1000:1000

EXPOSE 3000

# Standalone output emits server.js at the package root.
CMD ["node", "server.js"]

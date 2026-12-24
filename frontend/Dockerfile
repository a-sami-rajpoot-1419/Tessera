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

# No build arguments: the server reads its configuration at request time.
RUN pnpm build

# ─── 3. Runtime ───────────────────────────────────────────────────────────────
FROM node:26-alpine AS runner

WORKDIR /app

ENV NODE_ENV=production
# Listen on every interface of the container.
ENV HOSTNAME=0.0.0.0
# Many hosts set PORT themselves; 3000 otherwise.
ENV PORT=3000

# Standalone output bundles only the modules actually imported. The server runs as the
# image's unprivileged `node` user (1000:1000) and cannot write its own code.
COPY --from=builder /app/.next/standalone ./
COPY --from=builder /app/.next/static ./.next/static
# The one directory it writes: Next.js's image-optimisation cache.
RUN mkdir -p .next/cache && chown 1000:1000 .next/cache
# The server is started with node alone. npm would only add its own dependencies to patch.
RUN rm -rf /usr/local/lib/node_modules/npm /usr/local/bin/npm /usr/local/bin/npx
USER 1000:1000

EXPOSE 3000

# Standalone output emits server.js at the package root.
CMD ["node", "server.js"]

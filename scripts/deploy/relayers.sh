#!/usr/bin/env bash
# Builds the relayer image, pushes it to GitHub's registry and asks the server to run it.
# The server replaces the operators one at a time and returns to the old image by itself if
# the new one does not become ready (deploy/server/deploy).
#
#   REGISTRY_TOKEN IMAGE_REPO DEPLOY_HOST DEPLOY_KEY DEPLOY_KNOWN_HOSTS
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
: "${REGISTRY_TOKEN:?}" "${IMAGE_REPO:?}" "${DEPLOY_HOST:?}" "${DEPLOY_KEY:?}" "${DEPLOY_KNOWN_HOSTS:?}"
SHA=$(git rev-parse HEAD)
TAG=$IMAGE_REPO:$SHA
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

docker login "${IMAGE_REPO%%/*}" -u github --password-stdin <<<"$REGISTRY_TOKEN" >/dev/null
# Go's downloads and unchanged packages come from the last build's cache in the registry.
docker buildx create --use --name tessera >/dev/null
docker buildx build --platform linux/arm64 --provenance=false --load -t "$TAG" \
  --label "org.opencontainers.image.source=${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-}" \
  --label "org.opencontainers.image.revision=$SHA" --label org.opencontainers.image.licenses=Apache-2.0 \
  --label org.opencontainers.image.title=tessera-relayer \
  --build-arg "VERSION=2.0.0-${SHA:0:12}" \
  --cache-from "type=registry,ref=$IMAGE_REPO:buildcache" --cache-to "type=registry,ref=$IMAGE_REPO:buildcache,mode=max" \
  relayer
docker run --rm "$TAG" --version
docker push --quiet "$TAG" >/dev/null
DIGEST=$(docker inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$TAG" | sed -n "s|^$IMAGE_REPO@||p" | head -1)
[[ $DIGEST =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no digest for $TAG" >&2; exit 1; }

echo "$DEPLOY_KEY" >"$WORK/key"
echo "$DEPLOY_KNOWN_HOSTS" >"$WORK/known_hosts"
SETTINGS=$(cat deploy/relayers/compose.yml deployments/testnet.json | sha256sum | cut -d' ' -f1)
echo "rolling out $DIGEST"
ssh -i "$WORK/key" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$WORK/known_hosts" \
  -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=8 \
  "tessera-deploy@$DEPLOY_HOST" "deploy $DIGEST $SETTINGS" <<<"$REGISTRY_TOKEN"

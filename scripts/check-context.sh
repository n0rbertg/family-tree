#!/usr/bin/env bash
# Proves that .dockerignore keeps secrets and host-only files out of the Docker
# build context, at any depth.
#
# It builds a throw-away context: the repository's real .dockerignore plus
# dummy files with the names that must never reach the builder (and a few that
# must). The context is sent to the dedicated buildx builder with a two-line
# Dockerfile (FROM scratch / COPY . /) and exported to a temporary folder, so
# what is checked is what BuildKit really accepts, not a guess at its pattern
# rules. Nothing of the repository itself is sent, no image is produced, and
# the temporary folder is removed again.
#
#   scripts/check-context.sh          (or: make context-check; part of make test)
set -euo pipefail

BUILDER="${BUILDER:-familytree}"
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/familytree-context.XXXXXX")"
trap 'rm -rf -- "$WORK"' EXIT

# Must NOT be in the context.
excluded=(
  .env
  .env.production
  secrets.env
  web/.env
  web/.env.local
  web/.env.production
  web/.env.production.local
  web/secrets.env
  web/src/.env
  web/src/lib/settings.local
  internal/httpd/.env
  internal/auth/test.env
  cmd/familytree/.env.development
  tools/fixturegen/.env
  web/node_modules/pkg/index.js
  web/src/node_modules/pkg/index.js
  web/dist/index.html
  internal/webui/dist/index.html
  internal/webui/dist/assets/index-AAAAAAAA.js
  deploy/install.sh
  docs/OPERATIONS.md
  out/web-dist/index.html
  .git/config
)
# MUST be in the context (the build needs them).
included=(
  go.mod
  cmd/familytree/main.go
  internal/httpd/server.go
  internal/i18n/hu.json
  internal/webui/dist/.placeholder
  web/package.json
  web/.npmrc
  web/src/main.ts
  web/src/lib/environment.ts
  web/public/robots.txt
)

mkdir -p "$WORK/ctx" "$WORK/out"
cp -- "$ROOT/.dockerignore" "$WORK/ctx/.dockerignore"
for f in "${excluded[@]}" "${included[@]}"; do
  mkdir -p -- "$WORK/ctx/$(dirname -- "$f")"
  printf 'dummy\n' > "$WORK/ctx/$f"
done
# Kept outside the context so that .dockerignore cannot hide it.
printf 'FROM scratch\nCOPY . /\n' > "$WORK/Dockerfile.context"

BUILDX_GIT_INFO=false docker buildx build --builder "$BUILDER" --quiet --file "$WORK/Dockerfile.context" \
  --output "type=local,dest=$WORK/out" "$WORK/ctx" >/dev/null

fail=0
for f in "${excluded[@]}"; do
  if [ -e "$WORK/out/$f" ]; then echo "context-check: FAIL  $f reached the builder" >&2; fail=1; fi
done
for f in "${included[@]}"; do
  if [ ! -e "$WORK/out/$f" ]; then echo "context-check: FAIL  $f is missing from the context" >&2; fail=1; fi
done
# Whatever the lists above forgot: no env-like name anywhere in what was sent.
stray="$(cd "$WORK/out" && find . \( -name '.env' -o -name '.env.*' -o -name '*.env' -o -name '*.local' -o -name node_modules \) -print)"
if [ -n "$stray" ]; then
  echo "context-check: FAIL  env files or node_modules in the context:" >&2
  printf '%s\n' "$stray" >&2
  fail=1
fi

if [ "$fail" != 0 ]; then
  echo "context-check: .dockerignore lets files through that must stay on the host" >&2
  exit 1
fi
echo "context-check: ${#excluded[@]} host-only names kept out, ${#included[@]} build inputs kept in - ok"

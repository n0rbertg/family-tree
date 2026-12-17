#!/bin/sh
# Runs the browser tests inside the e2e-site-run stage of the Dockerfile
# (`make e2e`); the working directory is web/. The application under test is
# the real server binary ($E2E_BINARY, built by the e2e-server stage with the
# production page inside) behind the stand-in for nginx
# (e2e/site/standin.mjs). Nothing is built here.
#
# Everything worth keeping goes to $E2E_OUT. The script always exits 0 once
# it could record a result: the verdict is $E2E_OUT/exit-code, which the
# Makefile checks after exporting the folder, so that the screenshots and
# reports of a failed run can be looked at.
#
#   E2E_SPEC     Playwright file filter(s), e.g. "join" or "e2e/join.spec.ts:40"; empty = every spec
#   E2E_PROJECT  desktop or phone; empty = both
#   E2E_OUT      where the results go (default /out)
#   E2E_BINARY   the familytree binary
#   E2E_DIST     the production page as built into the binary, for the size report (optional)
#   E2E_FIXTURES testdata/fixtures
set -u
out="${E2E_OUT:-/out}"
mkdir -p "$out"
log="$out/log.txt"
: > "$log"

echo "== the application under test: ${E2E_BINARY:-(E2E_BINARY is not set)}" >> "$log"
"${E2E_BINARY:-/nonexistent}" version >> "$log" 2>&1
code=$?
if [ "$code" -eq 0 ] && [ -n "${E2E_DIST:-}" ]; then
  node e2e/bundle-sizes.mjs "$E2E_DIST" "$out/bundle.json" >> "$log" 2>&1
fi

if [ "$code" -eq 0 ]; then
  echo "== playwright test ${E2E_SPEC:-} ${E2E_PROJECT:+--project=$E2E_PROJECT}" >> "$log"
  # E2E_SPEC is split on spaces on purpose: several filters may be given.
  # shellcheck disable=SC2086
  E2E_OUT="$out" npx playwright test ${E2E_SPEC:-} ${E2E_PROJECT:+--project="$E2E_PROJECT"} >> "$log" 2>&1
  code=$?
fi

echo "$code" > "$out/exit-code"
node e2e/finish.mjs "$out" "$code" >> "$log" 2>&1
tail -n 120 "$log"
echo "e2e: exit code $code"
exit 0

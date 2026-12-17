# Family tree: toolchain, tests and runtime image in one file.
#
# Build through the Makefile: it checks the free disk space first and always
# uses the project's own buildx builder (`--builder familytree`), so the
# build cache stays in that builder and nothing else on the machine (other
# images, the default builder's cache) is used or evicted.
#
# There is deliberately no "# syntax=" line: the Dockerfile frontend built into
# the builder's BuildKit is used, so no extra frontend image is pulled.
#
# Stage map
#   node-base ─ web-lock ─ web-lock-out          make web-lock
#        └──── web-deps ─ web-src ─┬─ web-check   make web-check   (gate)
#                                  ├─ web-build ─ web-dist-out     make web-dist
#                                  └─ fmt-web
#   node-base ─ e2e-browser ─ e2e-site-run (+ web-src, e2e-server) ─ e2e-site-out   make e2e
#   go-base ─┬─ govulncheck-bin
#            ├─ tidy ─ tidy-out                   make tidy
#            ├─ fixtures ─ fixtures-out           make fixtures
#            ├─ gedvalidate-bin                   (tools/gedvalidate, own module)
#            └─ go-src ─┬─ go-test-run            make go-test
#                       ├─ fmt-go
#                       ├─ ged-validate (+ gedvalidate-bin)   make ged-validate (gate)
#                       ├─ go-cooldown            (gate)
#                       └─ go-full (+ web-build) ─┬─ go-test   (gate)
#                                                 ├─ e2e-server   (the binary make e2e tests)
#                                                 ├─ vuln      (gate)
#                                                 └─ build ─ final
#   test = web-check + go-test + go-cooldown + vuln + ged-validate   make test
#   build copies the five gate markers out of "test", so the image cannot be
#   built unless every check passed for exactly these sources.
#
# Base images are pinned by version AND digest (multi-arch index digests from
# `docker buildx imagetools inspect <image>`, looked up 2026-12-12).
#
# Network: steps that run third-party JavaScript (type check, lint, unit
# tests, bundling) use --network=none. Only the steps that must download
# (npm ci, npm audit, go mod download, the cooldown check, govulncheck) have
# network access.
#
# Release-age cooldown: nothing younger than the date the Makefile passes is
# taken. npm: `--before` when the lockfile is made (web-lock). Go: the
# go-cooldown gate checks every module in go.mod and the pinned govulncheck.

# govulncheck, pinned (v1.11.0 of 2026-12-10 is inside the cooldown).
ARG GOVULNCHECK_VERSION=v1.10.0

########## Node toolchain ######################################################

# Node 26 "Lithium" is the Active LTS line. 26.15.0 (2026-12-07) is held back by
# the 7-day release-age cooldown; the toolchain is build-time only.
FROM node:26.14.0-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS node-base
ENV CI=1 \
    NO_COLOR=1 \
    NPM_CONFIG_UPDATE_NOTIFIER=false \
    NPM_CONFIG_FUND=false
WORKDIR /src/web

# --- make web-lock: regenerate package-lock.json from package.json ------------
# NPM_BEFORE is the release-age cooldown: no version published on or after that
# date is taken. A pinned version newer than the date, or peer ranges that do
# not resolve, fail here.
#
# NPM_COOLDOWN_ALLOW lists exceptions as exact "name@version" (the Makefile
# passes it and says why each one is there). npm has no per-package
# cooldown, so npm-lock resolves twice: first with --before and WITHOUT the
# excepted packages (their own dependency ranges stand in for them, so those
# are still resolved under the cooldown), then without --before for the real
# package.json. The second pass may add the excepted packages and nothing
# else: every other entry of the lockfile must be identical to the first pass.
FROM node-base AS web-lock
ARG NPM_BEFORE
ARG NPM_COOLDOWN_ALLOW=
COPY <<'JS' /usr/local/bin/npm-lock.mjs
import { execFileSync } from 'node:child_process';
import { readFileSync, rmSync, writeFileSync } from 'node:fs';

const [before, ...allow] = process.argv.slice(2);
const fail = (message) => {
  console.error(`npm-lock: ${message}`);
  process.exit(1);
};
if (!/^\d{4}-\d{2}-\d{2}$/.test(before ?? '')) fail('NPM_BEFORE (YYYY-MM-DD) is required');
const npm = (...args) =>
  execFileSync('npm', args, { stdio: ['ignore', 'pipe', 'inherit'], encoding: 'utf8' });
const lockArgs = ['install', '--package-lock-only', '--ignore-scripts', '--no-audit'];
const readLock = () => JSON.parse(readFileSync('package-lock.json', 'utf8'));

console.log(`resolving with --before=${before}`);
if (allow.length === 0) {
  npm(...lockArgs, `--before=${before}`);
  process.exit(0);
}

const original = readFileSync('package.json', 'utf8');
const pkg = JSON.parse(original);
const firstPass = structuredClone(pkg);
for (const spec of allow) {
  const at = spec.lastIndexOf('@');
  const name = spec.slice(0, at);
  const version = spec.slice(at + 1);
  const section = ['dependencies', 'devDependencies'].find((s) => pkg[s]?.[name] !== undefined);
  if (at < 1 || !section || pkg[section][name] !== version) {
    fail(`exception "${spec}" is not an exact pin of package.json (remove it from NPM_COOLDOWN_ALLOW)`);
  }
  const text = npm('view', spec, 'dependencies', '--json').trim();
  const ranges = text === '' ? {} : JSON.parse(text);
  delete firstPass[section][name];
  for (const [dep, range] of Object.entries(ranges)) {
    if (firstPass.dependencies?.[dep] === undefined && firstPass.devDependencies?.[dep] === undefined) {
      firstPass[section][dep] = range;
    }
  }
}
writeFileSync('package.json', `${JSON.stringify(firstPass, null, 2)}\n`);
rmSync('package-lock.json', { force: true });
npm(...lockArgs, `--before=${before}`);
const cooled = readLock().packages;

writeFileSync('package.json', original);
npm(...lockArgs);
const final = readLock().packages;
const seen = new Set();
for (const [path, entry] of Object.entries(final)) {
  if (path === '') continue;
  const name = entry.name ?? path.slice(path.lastIndexOf('node_modules/') + 'node_modules/'.length);
  const spec = `${name}@${entry.version}`;
  if (allow.includes(spec)) {
    seen.add(spec);
    console.log(`cooldown exception (NPM_COOLDOWN_ALLOW): ${spec}`);
    continue;
  }
  const first = cooled[path];
  if (!first || first.version !== entry.version || first.integrity !== entry.integrity) {
    fail(`${path} ${entry.version} is not what --before=${before} resolves to (${first?.version ?? 'absent'})`);
  }
}
for (const spec of allow) if (!seen.has(spec)) fail(`exception "${spec}" is not in the lockfile`);
console.log(`lockfile: ${Object.keys(final).length - 1} packages, ${seen.size} cooldown exception(s)`);
JS
COPY web/package.json web/.npmrc ./
RUN --mount=type=cache,target=/root/.npm,id=familytree-npm \
    node /usr/local/bin/npm-lock.mjs "${NPM_BEFORE}" ${NPM_COOLDOWN_ALLOW}

FROM scratch AS web-lock-out
COPY --from=web-lock /src/web/package-lock.json /package-lock.json

# --- dependencies exactly as locked; install scripts never run ----------------
FROM node-base AS web-deps
COPY web/package.json web/package-lock.json web/.npmrc ./
RUN --mount=type=cache,target=/root/.npm,id=familytree-npm \
    npm ci --ignore-scripts --no-audit \
 && npm ls --all >/dev/null

FROM web-deps AS web-src
COPY internal/i18n/hu.json internal/i18n/en.json /src/internal/i18n/
COPY web/ ./
# Second lock behind .dockerignore: no env file may reach the frontend build
# (vite.config.ts reads none, but nothing here should depend on that alone),
# and public/assets must not exist: dist/assets/ is cached for ever and holds
# only Vite's content-hashed output.
RUN found="$(find /src -path /src/web/node_modules -prune -o \
        \( -name '.env' -o -name '.env.*' -o -name '*.env' -o -name '*.local' \) -print)"; \
    if [ -n "$found" ]; then \
      echo "env files in the build context (fix .dockerignore; see scripts/check-context.sh):" >&2; \
      echo "$found" >&2; exit 1; \
    fi; \
    if [ -e public/assets ]; then \
      echo "web/public/assets exists: files there would be served as immutable. Put them elsewhere in public/." >&2; exit 1; \
    fi

# --- gate: type check, lint, format check, unit tests, audit ------------------
FROM web-src AS web-check
# NONCE changes the cache key so `make test` / `make web-check` really re-run.
ARG NONCE=
# The sample trees of testdata/fixtures are read by the unit tests of the
# whole-tree layout (src/lib/tree/whole), mounted read-only at ../testdata;
# go.mod by tests/notices.test.ts, which holds the licences of the Go side
# (notices/go-modules.txt) against it.
RUN --network=none \
    --mount=type=bind,source=testdata/fixtures,target=/src/testdata/fixtures \
    --mount=type=bind,source=go.mod,target=/src/go.mod \
    echo "web-check run ${NONCE:-cached-ok}" \
 && npm run check \
 && npm run lint \
 && npm run format:check \
 && npm run test
# Audit policy: anything that ships to the family's browsers ("dependencies":
# the packages whose code the page ships) must have NO known vulnerability of any
# severity, or the build stops. Build-only tooling is reported but does not
# gate: it runs without install scripts, without network and without secrets
# inside the builder, and its advisories are typically about dev servers that
# are never started here.
RUN --mount=type=cache,target=/root/.npm,id=familytree-npm \
    echo "audit run ${NONCE:-cached-ok}" \
 && npm audit --omit=dev --audit-level=low \
 && { npm audit --audit-level=high || echo "NOTE: advisories in build-only tooling (not gating, see Dockerfile)"; } \
 && touch /web-check.ok

# --- make web-unit: vitest only (FILTER= a file filter), for quick rounds -------
FROM web-src AS web-unit
ARG NONCE=
ARG VITEST_FILTER=
RUN --network=none \
    --mount=type=bind,source=testdata/fixtures,target=/src/testdata/fixtures \
    --mount=type=bind,source=go.mod,target=/src/go.mod \
    echo "web-unit run ${NONCE}" \
 && npx vitest run ${VITEST_FILTER}

# --- production bundle ---------------------------------------------------------
FROM web-src AS web-build
RUN --network=none \
    npm run build \
 && test -s dist/index.html \
 && if find dist -name '*.map' | grep -q .; then echo "source maps in the build" >&2; exit 1; fi \
 && ls -l dist dist/assets

# --- make web-dist: the bundle exported to out/web-dist/ for inspection --------
FROM scratch AS web-dist-out
COPY --from=web-build /src/web/dist/ /

# --- make fmt (frontend half): only files prettier changed end up in /out -----
FROM web-src AS fmt-web
ARG NONCE=
RUN --network=none <<'SH'
set -eu
mkdir -p /out/web
changed="$(npx prettier --list-different . || true)"
if [ -n "$changed" ]; then
  printf '%s\n' "$changed" | while IFS= read -r f; do
    npx prettier --write "$f"
    install -D -m 0644 "$f" "/out/web/$f"
  done
fi
echo "prettier: ${changed:-nothing to format}"
SH

# --- make web-fmt: the frontend half alone, for when somebody else is working
# on the Go files (make fmt writes reformatted Go files back as well) ----------
FROM scratch AS fmt-web-out
COPY --from=fmt-web /out/ /

########## Browser tests (make e2e) ##############################################

# Playwright's Chromium headless shell, nothing else: no other browser, no full
# Chrome, no xvfb. The browser is fetched by the playwright-core that the
# lockfile installed (copied out of web-deps, so this big layer is rebuilt only
# when that package changes, not on every dependency change), and it must find
# all its shared libraries or the stage fails. Test-only: nothing of this
# stage reaches the runtime image.
FROM node-base AS e2e-browser
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright
COPY --from=web-deps /src/web/node_modules/playwright-core/ /opt/playwright-core/
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      libasound2 libatk-bridge2.0-0 libatk1.0-0 libatspi2.0-0 libcairo2 libcups2 libdbus-1-3 \
      libdrm2 libgbm1 libglib2.0-0 libnspr4 libnss3 libpango-1.0-0 libx11-6 libxcb1 \
      libxcomposite1 libxdamage1 libxext6 libxfixes3 libxkbcommon0 libxrandr2 \
      libfontconfig1 libfreetype6 fonts-liberation fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* \
 && node /opt/playwright-core/cli.js install --only-shell chromium \
 && shell="$(find /ms-playwright -type f \( -name headless_shell -o -name chrome-headless-shell \) | head -n 1)" \
 && test -n "$shell" \
 && if ldd "$shell" | grep 'not found'; then echo "missing libraries for $shell" >&2; exit 1; fi \
 && rm -rf /tmp/* /root/.npm/_logs \
 && du -sh /ms-playwright

########## Go toolchain ########################################################

FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS go-base
ENV GOTOOLCHAIN=local \
    GOFLAGS=-mod=readonly \
    CGO_ENABLED=0 \
    GOCACHE=/root/.cache/go-build \
    GOMODCACHE=/go/pkg/mod
WORKDIR /src
# go-cooldown <YYYY-MM-DD> [path@version ...]: fails if a module of the build
# list (run it next to go.mod), or one of the extra modules named, was
# published on or after the date. $GO_COOLDOWN_ALLOW lists exceptions.
COPY <<'SH' /usr/local/bin/go-cooldown
#!/bin/sh
set -eu
before="${1:-}"
case "$before" in
  [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) ;;
  *) echo "go-cooldown: GO_BEFORE (YYYY-MM-DD) is required (the Makefile passes it)" >&2; exit 1 ;;
esac
shift
fmt='{{if not .Main}}{{.Path}} {{.Version}} {{if .Time}}{{.Time.UTC.Format "2006-01-02"}}{{else}}unknown{{end}}{{end}}'
list="$(mktemp)"
go list -m -f "$fmt" all | sed '/^$/d' > "$list"
for extra in "$@"; do
  GOFLAGS=-mod=mod go list -m -f "$fmt" "$extra" >> "$list"
done
test -s "$list" || { echo "go-cooldown: no modules found" >&2; exit 1; }
rc=0
while read -r path version date; do
  if [ "$date" = unknown ]; then
    # Not in the module cache with its timestamp yet: ask the proxy.
    date="$(GOFLAGS=-mod=mod go list -m -f '{{if .Time}}{{.Time.UTC.Format "2006-01-02"}}{{else}}unknown{{end}}' "$path@$version")"
  fi
  verdict=ok
  if [ "$date" = unknown ]; then
    verdict="FAIL (no publication date)"
  elif [ ! "$date" \< "$before" ]; then
    case " ${GO_COOLDOWN_ALLOW:-} " in
      *" $path@$version "*) verdict="allowed by GO_COOLDOWN_ALLOW" ;;
      *) verdict="FAIL (published on or after $before)" ;;
    esac
  fi
  printf 'go-cooldown: %-28s %-10s %s  %s\n' "$path" "$version" "$date" "$verdict"
  case "$verdict" in FAIL*) rc=1 ;; esac
done < "$list"
rm -f "$list"
if [ "$rc" != 0 ]; then
  echo "go-cooldown: pin the newest version published before $before, or, for a security release," >&2
  echo "go-cooldown: name it in GO_COOLDOWN_ALLOW and say in the commit why it cannot wait." >&2
fi
exit "$rc"
SH
RUN chmod 0755 /usr/local/bin/go-cooldown

# govulncheck, pinned (GOVULNCHECK_VERSION at the top). Built once and cached
# as a layer.
FROM go-base AS govulncheck-bin
ARG GOVULNCHECK_VERSION
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    GOFLAGS= GOBIN=/out go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}"

# --- make tidy: go mod tidy, result exported back to the working tree ----------
# `go mod tidy` adds a missing requirement at its LATEST version, so the
# cooldown is checked here too, before anything is written back.
FROM go-base AS tidy
ARG NONCE=
ARG GO_BEFORE
ARG GO_COOLDOWN_ALLOW=
COPY go.mod go.sum ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY tool[s]/ ./tools/
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    echo "tidy run ${NONCE}" \
 && GOFLAGS= go mod tidy -v && go mod download && go mod verify \
 && go-cooldown "${GO_BEFORE}"

FROM scratch AS tidy-out
COPY --from=tidy /src/go.mod /src/go.sum /

# --- Go sources (no frontend build: internal/webui/dist holds a placeholder) --
FROM go-base AS go-src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    go mod download && go mod verify
COPY cmd/ ./cmd/
COPY internal/ ./internal/
# Optional folders: a glob that matches nothing copies nothing instead of
# failing.
COPY tool[s]/ ./tools/
COPY testdat[a]/ ./testdata/
# Second lock behind .dockerignore, as in web-src.
RUN found="$(find /src \( -name '.env' -o -name '.env.*' -o -name '*.env' -o -name '*.local' \) -print)"; \
    if [ -n "$found" ]; then \
      echo "env files in the build context (fix .dockerignore; see scripts/check-context.sh):" >&2; \
      echo "$found" >&2; exit 1; \
    fi

# --- gate: release-age cooldown for Go modules -----------------------------------
FROM go-src AS go-cooldown
ARG GOVULNCHECK_VERSION
ARG GO_BEFORE
ARG GO_COOLDOWN_ALLOW=
ARG NONCE=
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    echo "go-cooldown run ${NONCE:-cached-ok}" \
 && go-cooldown "${GO_BEFORE}" "golang.org/x/vuln@${GOVULNCHECK_VERSION}" \
 && touch /go-cooldown.ok

# --- make go-test: quick, uncached run of chosen packages ----------------------
FROM go-src AS go-test-run
ARG GO_TEST_PKG=./...
ARG GO_TEST_ARGS=
ARG GO_TEST_FLAGS="-race -timeout 30m"
ARG NONCE=
# eval so that quoting inside ARGS survives, e.g. ARGS="-run 'TestA|TestB' -v".
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    echo "go-test run ${NONCE}" \
 && set -x \
 && CGO_ENABLED=1 eval "go test -count=1 ${GO_TEST_FLAGS} ${GO_TEST_ARGS} ${GO_TEST_PKG}"

# --- make fmt (Go half): only files gofmt changed end up in /out ---------------
FROM go-src AS fmt-go
ARG NONCE=
RUN <<'SH'
set -eu
mkdir -p /out
changed="$(gofmt -l .)"
if [ -n "$changed" ]; then
  printf '%s\n' "$changed" | while IFS= read -r f; do
    gofmt -w "$f"
    install -D -m 0644 "$f" "/out/$f"
  done
fi
echo "gofmt: ${changed:-nothing to format}"
SH

FROM scratch AS fmt-out
COPY --from=fmt-go /out/ /
COPY --from=fmt-web /out/ /

# --- make go-notices: web/notices/go-modules.txt written from go.mod ---------
# The licences of the Go side of the server (the Go standard library of the
# release in go.mod and every module go.mod requires), each with its LICENSE
# and PATENTS texts unchanged from GOROOT and the module cache. The web build
# puts the file into THIRD-PARTY-NOTICES.txt, and web/tests/notices.test.ts
# fails when go.mod and the file disagree: after a change of go.mod, run
# `make go-notices`. A module under another licence than BSD-3-Clause stops
# the generator; its section then has to be written by hand.
FROM go-base AS go-notices
ARG NONCE=
COPY <<'SH' /usr/local/bin/go-notices
#!/bin/sh
set -eu
rule='------------------------------------------------------------------------------'
release="$(awk '$1 == "toolchain" { sub(/^go/, "", $2); print $2; exit }' go.mod)"
[ -n "$release" ] || release="$(awk '$1 == "go" { print $2; exit }' go.mod)"
[ -n "$release" ] || { echo "go-notices: no go line in go.mod" >&2; exit 1; }
if grep -Eq '^[[:space:]]*(replace|exclude)([[:space:]]|[(])' go.mod; then
  echo "go-notices: go.mod replaces or excludes a module; write its notice by hand" >&2; exit 1
fi
# Every module go.mod requires (direct and indirect), as "path version".
required="$(awk '
  { sub(/\/\/.*/, "") }
  $1 == "require" && $2 == "(" { inside = 1; next }
  inside && $1 == ")" { inside = 0; next }
  inside && NF >= 2 { print $1, $2; next }
  $1 == "require" && NF >= 3 { print $2, $3 }
' go.mod | LC_ALL=C sort)"
[ -n "$required" ] || { echo "go-notices: go.mod requires no module" >&2; exit 1; }
modules=''
while read -r path version; do
  dir="$(go list -m -f '{{if eq .Version "'"$version"'"}}{{.Dir}}{{end}}' "$path")"
  modules="$modules$path $version $dir
"
done <<LIST
$required
LIST
modules="$(printf '%s' "$modules" | sed '/^$/d')"
# licence DIR NAME: the licence of the texts in DIR. Only BSD-3-Clause with
# a PATENTS grant is recognised (what the Go project ships).
licence() {
  if [ ! -s "$1/LICENSE" ] || [ ! -s "$1/PATENTS" ]; then
    echo "go-notices: $2 has no LICENSE and PATENTS" >&2; return 1
  fi
  if grep -q 'Redistribution and use in source and binary forms' "$1/LICENSE" \
    && grep -q 'Neither the name of' "$1/LICENSE" \
    && grep -q 'Additional IP Rights Grant (Patents)' "$1/PATENTS"; then
    echo BSD-3-Clause
  else
    echo "go-notices: $2 is not BSD-3-Clause with a PATENTS grant; write its notice by hand" >&2; return 1
  fi
}
goroot="$(go env GOROOT)"
std="$(licence "$goroot" "the Go standard library")"
list="  Go standard library go$release ($std)"
sections=''
while read -r path version dir; do
  if [ -z "$dir" ]; then echo "go-notices: $path $version is not in the module cache" >&2; exit 1; fi
  lic="$(licence "$dir" "$path")"
  list="$list
  $path $version ($lic)"
done <<LIST
$modules
LIST
# section NAME LICENCE SOURCE DIR
section() {
  printf '\n%s\n%s\nLicence: %s\nSource: %s\n%s\n\n' "$rule" "$1" "$2" "$3" "$rule"
  cat "$4/LICENSE"
  echo
  cat "$4/PATENTS"
}
printf '%s\n' \
  'Go modules compiled into the server' \
  '' \
  'The server program of this site is written in Go. It contains the Go' \
  'standard library and the Go modules listed here, at the versions named in' \
  'go.mod. Each is given with its licence and the licence texts it is' \
  'distributed with (LICENSE and PATENTS, copied unchanged from the Go' \
  'distribution and from each module as `go mod download` fetches it).' \
  ''
printf '%s\n' "$list"
section "Go standard library go$release" "$std" "https://go.googlesource.com/go/+/refs/tags/go$release" "$goroot"
while read -r path version dir; do
  section "$path $version" "BSD-3-Clause" "https://pkg.go.dev/$path@$version" "$dir"
done <<LIST
$modules
LIST
SH
RUN chmod 0755 /usr/local/bin/go-notices
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    echo "go-notices run ${NONCE}" \
 && go mod download && go mod verify \
 && mkdir -p /out \
 && go-notices > /out/go-modules.txt

FROM scratch AS go-notices-out
COPY --from=go-notices /out/go-modules.txt /go-modules.txt

# --- make fixtures: regenerate testdata/fixtures/ ------------------------------
# Only the generator's own folder is copied: it imports nothing but the
# standard library (and must not import the engine it is a cross-check for),
# so it builds without network and while other packages are mid-edit.
FROM go-base AS fixtures
ARG NONCE=
ARG FIXTURE_ARGS=
COPY go.mod go.sum ./
COPY tools/fixturegen/ ./tools/fixturegen/
RUN --network=none \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    echo "fixtures run ${NONCE}" \
 && go run ./tools/fixturegen -out /out/testdata/fixtures ${FIXTURE_ARGS}

FROM scratch AS fixtures-out
COPY --from=fixtures /out/ /

# --- Go sources with the real frontend build embedded --------------------------
FROM go-src AS go-full
COPY --from=web-build /src/web/dist/ ./internal/webui/dist/

########## Browser tests of the application (make e2e) ###########################

# The server binary the browser tests run against: the same sources and the
# same embedded page as the image's binary, built without waiting for the
# gates (the tests are for finding out, not for shipping; `build` below is
# the only stage whose binary reaches an image).
FROM go-full AS e2e-server
RUN --network=none \
    --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    test -s internal/webui/dist/index.html \
 && CGO_ENABLED=0 go build -trimpath -buildvcs=false \
      -ldflags "-X familytree/internal/buildinfo.Version=e2e" \
      -o /out/familytree ./cmd/familytree \
 && /out/familytree version

# The run: Playwright (sources and node_modules from web-src as a bind mount)
# drives Chromium against that binary, which a stand-in for nginx
# (web/e2e/site/standin.mjs) starts on a scratch data folder for every test
# and fronts with TLS on the site's host names (example names). Offline: the
# names resolve to loopback inside the browser. Everything worth keeping goes
# to /out. The step itself always succeeds; the verdict is /out/exit-code,
# which the Makefile checks after exporting /out (so that screenshots and
# reports of a failed run can be looked at).
#   E2E_SPEC     Playwright file filter, e.g. "join" or "e2e/join.spec.ts:40"
#   E2E_PROJECT  desktop (1280x800) or phone (390x844); empty = both
FROM e2e-browser AS e2e-site-run
ARG E2E_SPEC=
ARG E2E_PROJECT=
ARG NONCE=
RUN --network=none \
    --mount=type=bind,from=web-src,source=/src,target=/src,rw \
    --mount=type=bind,from=web-build,source=/src/web/dist,target=/e2e/dist \
    --mount=type=bind,from=e2e-server,source=/out/familytree,target=/e2e/familytree \
    --mount=type=bind,source=testdata/fixtures,target=/e2e/fixtures \
    echo "e2e run ${NONCE}" \
 && mkdir -p /out \
 && E2E_OUT=/out E2E_BINARY=/e2e/familytree E2E_DIST=/e2e/dist E2E_FIXTURES=/e2e/fixtures \
    sh e2e/run.sh

FROM scratch AS e2e-site-out
COPY --from=e2e-site-run /out/ /

# --- gate: gofmt, vet, race tests (against the real embedded frontend) ---------
# Runs after the frontend gate, not beside it: both are heavy on processor
# time and carry checks that measure it, and on a 2-core machine the two
# together pushed the race-enabled Go tests past their time limit. The
# -timeout is the test binary's kill switch for such a machine (Go's default
# of 10 minutes is close to what one package takes there under -race); it
# stops a hung run, and no test or bound depends on it.
FROM go-full AS go-test
ARG NONCE=
COPY --from=web-check /web-check.ok /tmp/web-check.ok
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    echo "go-test gate ${NONCE:-cached-ok}" \
 && unformatted="$(gofmt -l .)" \
 && if [ -n "$unformatted" ]; then echo "not gofmt-formatted (run 'make fmt'):" >&2; echo "$unformatted" >&2; exit 1; fi \
 && go vet ./... \
 && CGO_ENABLED=1 FT_REQUIRE_WEB_BUILD=1 go test -race -timeout 30m ${NONCE:+-count=1} ./... \
 && touch /go-test.ok

# --- gate: known vulnerabilities reachable from our code ------------------------
FROM go-full AS vuln
ARG NONCE=
COPY --from=govulncheck-bin /out/govulncheck /usr/local/bin/govulncheck
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    echo "govulncheck run ${NONCE:-cached-ok}" \
 && govulncheck ./... \
 && touch /vuln.ok

# --- gate: strict external GEDCOM 5.5.1 validation (make ged-validate) ----------
# tools/gedvalidate is a module of its own: the third-party validator it wraps
# (github.com/cacack/gedcom-go, pinned in its go.mod, under the same
# release-age cooldown) never enters the application's module graph, and the
# tool imports nothing from the application. Its own tests prove that it
# catches deliberately broken files.
FROM go-base AS gedvalidate-bin
ARG GO_BEFORE
ARG GO_COOLDOWN_ALLOW=
COPY tools/gedvalidate/ ./
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    go mod download && go mod verify \
 && GOFLAGS= go mod tidy -diff \
 && go-cooldown "${GO_BEFORE}" \
 && unformatted="$(gofmt -l .)" \
 && if [ -n "$unformatted" ]; then echo "not gofmt-formatted: $unformatted" >&2; exit 1; fi \
 && go vet ./... \
 && go test ./... \
 && go build -trimpath -o /out/gedvalidate .

# The files checked are written by the application itself: a test of
# internal/tree (TestValidationSamples) runs the service through an empty
# start, "start with yourself" and an import of the 2,000-person fixture
# followed by 200 random operations, and leaves each result in
# $FT_VALIDATION_OUT. Zero findings, or no image.
FROM go-src AS ged-validate
ARG NONCE=
COPY --from=gedvalidate-bin /out/gedvalidate /usr/local/bin/gedvalidate
RUN --network=none \
    --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    echo "ged-validate run ${NONCE:-cached-ok}" \
 && mkdir -p /tmp/ged-samples \
 && FT_VALIDATION_OUT=/tmp/ged-samples go test -count=1 -run '^TestValidationSamples$' ./internal/tree \
 && gedvalidate -v -allow _UID,_PRIM \
      /tmp/ged-samples/empty.ged \
      /tmp/ged-samples/one-person.ged \
      /tmp/ged-samples/big-after-200-operations.ged \
      testdata/fixtures/small.ged testdata/fixtures/big.ged \
 && touch /ged-validate.ok

# --- make test: everything -------------------------------------------------------
FROM scratch AS test
COPY --from=web-check /web-check.ok /web-check.ok
COPY --from=go-test /go-test.ok /go-test.ok
COPY --from=go-cooldown /go-cooldown.ok /go-cooldown.ok
COPY --from=vuln /vuln.ok /vuln.ok
COPY --from=ged-validate /ged-validate.ok /ged-validate.ok

# --- static binary ---------------------------------------------------------------
FROM go-full AS build
# Explicit dependency on every gate: no markers, no binary, no image.
COPY --from=test /web-check.ok /go-test.ok /go-cooldown.ok /vuln.ok /ged-validate.ok /gates/
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod,id=familytree-gomod \
    --mount=type=cache,target=/root/.cache/go-build,id=familytree-gobuild \
    test -s internal/webui/dist/index.html \
 && CGO_ENABLED=0 go build -trimpath -buildvcs=false \
      -ldflags "-s -w -X familytree/internal/buildinfo.Version=${VERSION}" \
      -o /out/familytree ./cmd/familytree \
 && /out/familytree version

########## Runtime image ########################################################

# distroless static, Debian 13, non-root variant: no shell, no package manager,
# CA certificates and tzdata included. UID/GID 65532.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS final
ARG VERSION=dev
LABEL org.opencontainers.image.title="familytree" \
      org.opencontainers.image.description="Private family tree website (single static binary)" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/familytree /familytree
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/familytree", "healthcheck"]
ENTRYPOINT ["/familytree"]
CMD ["serve"]

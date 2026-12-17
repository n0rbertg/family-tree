# Family tree: every build, test and formatting step runs inside a buildx
# builder of its own, "familytree" (`make builder` creates it). Nothing here
# needs Go or Node on the machine, only Docker with buildx. The default Docker
# builder is never used: the project's build cache lives in its own builder
# and can be removed with it (`docker buildx rm familytree`) without touching
# any other image or cache on the machine.
#
#   make help

SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help
MAKEFLAGS += --no-builtin-rules --no-print-directory

# --- the builder and the free-space floor -----------------------------------
# The name of the dedicated builder (fixed: every target and
# scripts/check-context.sh use it).
override BUILDER := familytree
# Every build target first checks that at least this many GiB are free on /
# (where Docker keeps its data by default), so that a build never fills the
# disk. A higher floor: `make image MIN_FREE_GB=8` on the command line (an
# environment variable of that name is ignored, so a stray export cannot lower
# it). A floor below 4 also needs ALLOW_LOW_DISK=1.
MIN_FREE_GB := 4
ALLOW_LOW_DISK ?=

# --- knobs --------------------------------------------------------------------
# go-test: which packages, extra `go test` arguments, default flags.
PKG ?= ./...
ARGS ?=
# The test binary's kill switch (`go test -timeout`) is set for a 2-core
# machine: the race-enabled tests of one package take several minutes there,
# close to Go's default of 10 minutes. It only stops a hung run sooner or later;
# no test or bound depends on it.
GO_TEST_FLAGS ?= -race -timeout 30m
# Release-age cooldown: nothing published on or after this date is taken.
# web-lock passes it to npm when the lockfile is regenerated.
NPM_BEFORE ?= 2026-12-05
# The same rule for Go: `make test`, `make image` and `make tidy` fail if any
# module in go.mod (or the pinned govulncheck) was published on or after it.
GO_BEFORE ?= $(NPM_BEFORE)
# Exceptions, space separated, e.g. "golang.org/x/crypto@v0.99.1" for a
# security release that cannot wait. Say in the commit why each one is needed.
GO_COOLDOWN_ALLOW ?=
# The same for npm, as exact "name@version", space separated. web-lock lets
# these through the cooldown and nothing else (see the Dockerfile).
# Topola 4.1.0 (published 2026-12-11) is the version the tree view's layout
# was built and measured against.
NPM_COOLDOWN_ALLOW ?= topola@4.1.0
# e2e: which specs (a Playwright file filter, e.g. SPEC=join or
# SPEC=e2e/join.spec.ts:40), which project (PROJECT=desktop is 1280x800,
# PROJECT=phone is 390x844; empty = both) and where the results go.
SPEC ?=
PROJECT ?=
# web-unit: which vitest files (a path filter, e.g. FILTER=src/lib/tree/whole).
FILTER ?=
E2E_OUT ?= out/e2e
# web-fmt-out: a folder of its own for every run, so nothing old is in it.
FMT_OUT ?= out/web-fmt/$(shell date -u +%Y%m%dT%H%M%SZ)

# BuildKit of the dedicated builder, pinned by version and index digest
# (`docker buildx imagetools inspect moby/buildkit:<version>`). The Dockerfile
# has no "# syntax=" line, so this image is also the Dockerfile frontend. It
# takes effect when the builder is created; an existing builder is not touched.
BUILDKIT_IMAGE ?= moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c

# Version baked into the binary and used as image tag: git short SHA, with
# "-dirty" when there are uncommitted changes; "dev" before the first commit.
GIT_SHA := $(shell git rev-parse --short HEAD 2>/dev/null)
GIT_DIRTY := $(shell test -z "$$(git status --porcelain 2>/dev/null)" || echo -dirty)
VERSION ?= $(if $(GIT_SHA),$(GIT_SHA)$(GIT_DIRTY),dev)

IMAGE := familytree
NONCE = $(shell date +%s%N)

BUILD = docker buildx build --builder $(BUILDER) --progress=plain --file Dockerfile
# For every target whose build reaches the Go cooldown gate.
COOLDOWN_ARGS = --build-arg GO_BEFORE=$(GO_BEFORE) --build-arg GO_COOLDOWN_ALLOW="$(GO_COOLDOWN_ALLOW)"
# Checks produce no image; their result lives in the builder's own cache only.
NO_OUTPUT = --output type=cacheonly

.PHONY: help
help: ## Show this help
	@echo "Family tree - make targets (builds and tests run in the '$(BUILDER)' buildx builder)"
	@echo
	@grep -hE '^[a-z][a-z0-9-]*:.*## ' $(MAKEFILE_LIST) | sed -E 's/^([a-z0-9-]+):.*## (.*)$$/  \1\t\2/' | expand -t 14
	@echo
	@echo "Examples:"
	@echo "  make go-test PKG=./internal/httpd ARGS='-run TestHealthz -v'"
	@echo "  make web-lock NPM_BEFORE=2026-12-05"
	@echo "  make test GO_BEFORE=2026-12-05 GO_COOLDOWN_ALLOW='golang.org/x/crypto@v0.99.1'"
	@echo "  make image            # familytree:$(VERSION) and familytree:current"
	@echo "  make e2e SPEC=join PROJECT=phone   # one spec file, 390x844 only; results in out/e2e/"
	@echo "  make image MIN_FREE_GB=8           # insist on more free space before building"
	@echo "  make go-notices                    # after a change of go.mod: web/notices/go-modules.txt"

.PHONY: disk-check
disk-check: ## Fail unless MIN_FREE_GB (default 4) GiB are free on /
	@case "$(MIN_FREE_GB)" in ''|*[!0-9]*) \
		echo "disk-check: MIN_FREE_GB must be a whole number of GiB, not '$(MIN_FREE_GB)'" >&2; exit 1 ;; esac; \
	if [ "$(MIN_FREE_GB)" -lt 4 ] && [ "$(ALLOW_LOW_DISK)" != 1 ]; then \
		echo "disk-check: a floor of $(MIN_FREE_GB) GB is below 4 GB; say ALLOW_LOW_DISK=1 as well if that is really meant. Nothing was built." >&2; \
		exit 1; \
	fi; \
	avail_kb="$$(df --output=avail -k / | tail -n 1 | tr -d ' ')"; \
	avail_gb="$$(awk -v kb="$$avail_kb" 'BEGIN { printf "%.1f", kb / 1048576 }')"; \
	if [ "$$avail_kb" -lt "$$(( $(MIN_FREE_GB) * 1048576 ))" ]; then \
		echo "disk-check: only $$avail_gb GB free on /, below the floor of $(MIN_FREE_GB) GB. Nothing was built." >&2; \
		echo "disk-check: make room first, or set another floor with MIN_FREE_GB=<GiB> if the build fits." >&2; \
		exit 1; \
	fi; \
	echo "disk-check: $$avail_gb GB free on / (floor $(MIN_FREE_GB) GB) - ok"

.PHONY: builder-check
builder-check:
	@docker buildx inspect $(BUILDER) >/dev/null 2>&1 || { \
		echo "buildx builder '$(BUILDER)' does not exist. Create it with 'make builder'." >&2; exit 1; }

.PHONY: builder
builder: disk-check ## Create the dedicated buildx builder if it is missing
	@if docker buildx inspect $(BUILDER) >/dev/null 2>&1; then \
		echo "builder '$(BUILDER)' already exists (left as it is; a new one would use $(BUILDKIT_IMAGE))"; \
	else \
		docker buildx create --name $(BUILDER) --driver docker-container \
			--config deploy/buildkitd.toml \
			--driver-opt image=$(BUILDKIT_IMAGE),memory=4g,memory-swap=4g,cpu-shares=256; \
	fi

.PHONY: context-check
context-check: disk-check builder-check ## Prove that .dockerignore keeps env files and host-only files out of the build context
	@BUILDER=$(BUILDER) scripts/check-context.sh

.PHONY: test
test: disk-check builder-check context-check ## Everything: context check, frontend checks, go vet + race tests, module cooldown, govulncheck, strict GEDCOM validation (always re-runs)
	$(BUILD) --target test $(COOLDOWN_ARGS) --build-arg NONCE=$(NONCE) $(NO_OUTPUT) .
	@echo "make test: all checks passed"

.PHONY: go-test
go-test: export GO_TEST_PKG = $(PKG)
go-test: export GO_TEST_ARGS = $(ARGS)
go-test: export GO_TEST_FLAGS := $(GO_TEST_FLAGS)
go-test: disk-check builder-check ## Go tests only, always re-run (PKG=./internal/x ARGS='-run TestY -v')
	$(BUILD) --target go-test-run --build-arg GO_TEST_PKG --build-arg GO_TEST_ARGS --build-arg GO_TEST_FLAGS \
		--build-arg NONCE=$(NONCE) $(NO_OUTPUT) .

.PHONY: web-check
web-check: disk-check builder-check ## Frontend only: svelte-check, eslint, prettier --check, vitest, npm audit
	$(BUILD) --target web-check --build-arg NONCE=$(NONCE) $(NO_OUTPUT) .

.PHONY: vuln
vuln: disk-check builder-check ## govulncheck against today's vulnerability database
	$(BUILD) --target vuln --build-arg NONCE=$(NONCE) $(NO_OUTPUT) .

.PHONY: ged-validate
ged-validate: disk-check builder-check ## Strict external GEDCOM 5.5.1 validation of what the tree engine writes (part of make test)
	$(BUILD) --target ged-validate $(COOLDOWN_ARGS) --build-arg NONCE=$(NONCE) $(NO_OUTPUT) .

.PHONY: fmt
fmt: disk-check builder-check ## gofmt + prettier; only files whose formatting changed are written back
	$(BUILD) --target fmt-out --build-arg NONCE=$(NONCE) --output type=local,dest=. .

.PHONY: web-fmt
web-fmt: disk-check builder-check ## prettier only: reformatted files under web/ are written back, Go files are left alone
	$(BUILD) --target fmt-web-out --build-arg NONCE=$(NONCE) --output type=local,dest=. .

# The generator's output is exported to out/fixtures first and then copied
# over testdata/fixtures, so a failed run leaves the committed files alone and
# portraits the generator no longer produces are removed (their file name is
# the hash of their content). A Go test fails when the committed files differ
# from what the generator writes. FIXTURE_ARGS=-stats prints a summary.
FIXTURE_ARGS ?=
.PHONY: fixtures
fixtures: disk-check builder-check ## Regenerate testdata/fixtures/ (sample trees and portraits; deterministic)
	@rm -rf out/fixtures
	$(BUILD) --target fixtures-out --build-arg NONCE=$(NONCE) --build-arg FIXTURE_ARGS="$(FIXTURE_ARGS)" \
		--output type=local,dest=out/fixtures .
	@test -s out/fixtures/testdata/fixtures/big.ged
	@mkdir -p testdata/fixtures/media
	@for f in testdata/fixtures/media/*.jpg; do \
		[ ! -e "$$f" ] || [ -e "out/fixtures/$$f" ] || rm -f -- "$$f"; \
	done
	@cp -R out/fixtures/testdata/fixtures/. testdata/fixtures/
	@rm -rf out/fixtures
	@echo "fixtures: $$(find testdata/fixtures -type f | wc -l) files in testdata/fixtures"

# The licences of the Go side (web/notices/go-modules.txt, part of the site's
# THIRD-PARTY-NOTICES.txt) written from go.mod, GOROOT and the module cache;
# a web test fails while the file does not match go.mod.
.PHONY: go-notices
go-notices: disk-check builder-check ## Rewrite web/notices/go-modules.txt (Go licences) from go.mod; run it after make tidy or a new Go release
	$(BUILD) --target go-notices-out --build-arg NONCE=$(NONCE) --output type=local,dest=web/notices .
	@echo "go-notices: web/notices/go-modules.txt written ($$(grep -cE '^  [^ ].* \([^()]+\)$$' web/notices/go-modules.txt) entries)"

.PHONY: tidy
tidy: disk-check builder-check ## go mod tidy; go.mod and go.sum are written back (fails on a module inside the cooldown)
	$(BUILD) --target tidy-out $(COOLDOWN_ARGS) --build-arg NONCE=$(NONCE) --output type=local,dest=. .

.PHONY: web-lock
web-lock: disk-check builder-check ## Regenerate web/package-lock.json (NPM_BEFORE=YYYY-MM-DD cooldown date)
	$(BUILD) --target web-lock-out --build-arg NPM_BEFORE=$(NPM_BEFORE) --build-arg NONCE=$(NONCE) \
		--build-arg NPM_COOLDOWN_ALLOW="$(NPM_COOLDOWN_ALLOW)" \
		--output type=local,dest=web .

.PHONY: web-unit
web-unit: disk-check builder-check ## vitest only, always re-run (FILTER='src/lib/tree/whole' picks test files)
	$(BUILD) --target web-unit --build-arg NONCE=$(NONCE) --build-arg VITEST_FILTER="$(FILTER)" $(NO_OUTPUT) .

.PHONY: web-dist
web-dist: disk-check builder-check ## Export the production frontend bundle to out/web-dist/ (to inspect sizes)
	$(BUILD) --target web-dist-out --output type=local,dest=out/web-dist .
	@find out/web-dist -type f -printf '%s bytes  %p\n' | sort -k3
	@for f in out/web-dist/assets/*.js; do printf '%s bytes gzipped  %s\n' "$$(gzip -9c "$$f" | wc -c)" "$$f"; done

# Browser tests. The build step succeeds whenever the tests could run; the
# verdict is the exit code Playwright left in $(E2E_OUT)/exit-code, checked
# after the export so that the screenshots and reports of a failed run are
# there to look at. The export overwrites files of the same name and deletes
# nothing: run.json in the folder lists what the last run wrote.
.PHONY: e2e
e2e: disk-check builder-check ## Browser tests of the real server behind a stand-in for nginx: Playwright + Chromium headless shell at 1280x800 and 390x844, hu-HU (SPEC=, PROJECT=); results in out/e2e/
	$(BUILD) --target e2e-site-out --build-arg NONCE=$(NONCE) --build-arg E2E_SPEC="$(SPEC)" \
		--build-arg E2E_PROJECT="$(PROJECT)" --output type=local,dest=$(E2E_OUT) .
	@code="$$(cat "$(E2E_OUT)/exit-code" 2>/dev/null || echo missing)"; \
	echo "e2e: results in $(E2E_OUT)/ (run.json, report.json, screenshots/, server-logs/, log.txt), exit code $$code"; \
	test "$$code" = 0

# For somebody who may not reformat other people's files (make fmt and make
# web-fmt write every reformatted file back): the same prettier run, with
# the reformatted copies in a new folder under out/web-fmt/ to pick one's
# own from. A file that is not there is formatted already.
.PHONY: web-fmt-out
web-fmt-out: FMT_DEST := $(FMT_OUT)
web-fmt-out: disk-check builder-check ## prettier only, the tree is not touched: reformatted copies go to a new folder under out/web-fmt/
	$(BUILD) --target fmt-web-out --build-arg NONCE=$(NONCE) --output type=local,dest=$(FMT_DEST) .
	@echo "web-fmt-out: reformatted copies in $(FMT_DEST)/web/ (nothing listed below = everything is formatted)"
	@if [ -d "$(FMT_DEST)" ]; then find "$(FMT_DEST)" -type f | sort; fi

.PHONY: image
image: disk-check builder-check ## Build the runtime image: familytree:<version> and familytree:current
	$(BUILD) --target final $(COOLDOWN_ARGS) --build-arg VERSION=$(VERSION) \
		--tag $(IMAGE):$(VERSION) --tag $(IMAGE):current --load .
	@docker image ls --format 'built {{.Repository}}:{{.Tag}}  {{.ID}}  {{.Size}}' $(IMAGE)

.PHONY: smoke
smoke: ## Run familytree:current on a spare loopback port and check it the way nginx would (PORT=18787)
	@scripts/smoke.sh

# The installer's own test, on this machine rather than in the builder: it
# starts a private nginx on loopback high ports (FT_TEST_HTTP=18080,
# FT_TEST_HTTPS=18443, FT_TEST_APP=18787) in a throw-away folder and runs
# every stage of deploy/install.sh in its sandbox mode. Needs no root.
.PHONY: deploy-test
deploy-test: ## Test deploy/install.sh and the nginx files in an unprivileged sandbox (needs nginx, openssl, curl and python3 on this machine)
	@for tool in nginx openssl curl python3; do \
		command -v "$$tool" >/dev/null 2>&1 || { echo "deploy-test: '$$tool' is not installed (needs nginx, openssl, curl, python3)" >&2; exit 1; }; \
	done
	@deploy/test/sandbox-test.sh

# The image is the one compose.standalone.yaml pins (by digest), run once
# without network: `caddy validate` with an English alias and without one.
.PHONY: caddy-check
caddy-check: disk-check ## Validate deploy/caddy/Caddyfile with the Caddy image that compose.standalone.yaml pins (docker run, no network)
	@image="$$(sed -nE 's/^[[:space:]]*image:[[:space:]]*(caddy:[^[:space:]]+).*$$/\1/p' compose.standalone.yaml | head -n 1)"; \
	test -n "$$image" || { echo "caddy-check: no caddy image in compose.standalone.yaml" >&2; exit 1; }; \
	for alias in family.example.org ''; do \
		echo "caddy-check: $$image, FT_HOST=csaladfa.example.org FT_ALIAS_HOST='$$alias'"; \
		docker run --rm --network none \
			-v "$(CURDIR)/deploy/caddy/Caddyfile:/etc/caddy/Caddyfile:ro" \
			-e FT_HOST=csaladfa.example.org -e FT_ALIAS_HOST="$$alias" \
			"$$image" caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile; \
	done; \
	echo "caddy-check: ok"

# Targets kept outside this file, in copies of the repository that have it.
-include scripts/public.mk

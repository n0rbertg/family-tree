# Családfa / Family Tree

A private family-tree website for one family. Relatives sign in with a personal invitation link, look at the
tree, add people and photos, and correct what they know; an administrator decides who may come in and who may
change things.

- **Hungarian and English.** The page speaks Hungarian by default and English on request (a switch on every page,
  the browser's language, or an optional second, English address). Names are shown in the order of the chosen
  language ("Kovács János" / "János Kovács").
- **Sign-in by invitation link.** Relatives have no password. An administrator makes a link for each person and
  sends it privately; opening it signs that device in. Administrators also come in by link and protect admin work
  with an admin password of their own.
- **Plain files, no database.** The tree is a GEDCOM 5.5.1 file (UTF-8) that Gramps, webtrees, MyHeritage,
  RootsMagic and Ancestry can read; photos are JPEG files beside it; accounts, sessions, the change journal and the
  audit log are small JSON/JSONL files. One folder is the whole site.
- **One small container.** One static Go binary serves the API and the embedded Svelte page, runs as an
  unprivileged user on a read-only file system, and listens only behind a reverse proxy (nginx or the bundled
  Caddy) that holds the TLS certificate.

What it is not: not a public genealogy site (nothing is visible without signing in, and there is no
self-registration), not a research tool for sources and citations, not a service for several families (one site
holds one tree), and not something that sends e-mail (links are passed on by the administrator). It reads and
writes GEDCOM 5.5/5.5.1, not GEDCOM 7, and an import replaces the whole tree (the old one is kept as a saved
state); it does not merge two files ([how to import](#importing-an-existing-family-tree-gedcom)).

How to run it day to day, and what to do when something is wrong: [`docs/OPERATIONS.md`](docs/OPERATIONS.md).
The HTTP API between the server and the page: [`docs/API.md`](docs/API.md).

## Screenshots

The interface is available in Hungarian and English; these pictures show the English one, with the invented
sample family that the tests use.

![The family tree centred on Zoltán Kovács: grandparents and parents above, his wife, sister and brother beside him, his children below; the side panel shows his note, his relatives and the buttons Edit, Add photo and Add a relative](docs/images/tree.png)

![The page of Zoltán Kovács: born 22 June 1968 in Budapest, a note, the buttons to edit and add, and his parents, wife, children, sister and brother](docs/images/person.png)

![The large view of one of his photos, "Photo 1 of 2", with a Next photo button](docs/images/photos.png)

!["Everyone on the tree" switched on: five generations on one map with aunts and uncles, cousins and in-laws, with Gergő Kovács selected](docs/images/everyone.png)

<table>
  <tr>
    <td><img src="docs/images/phone-tree.png" width="260" alt="The tree on a phone: Zoltán Kovács in the middle, his parents above, his wife beside him, the next generation below, and the Home, Search and Back buttons at the bottom"></td>
    <td><img src="docs/images/phone-person.png" width="260" alt="His page on a phone: photo, name, date and place of birth, note, and the buttons Show in the tree, Edit and Add photo"></td>
  </tr>
</table>

![The administrator's list of accounts: for each relative the role, which person in the tree they are, how many devices are signed in and when they were last seen](docs/images/admin.png)

## Requirements

- A Linux machine (a small server or a home machine) that is on all the time. Built and tested on x86-64.
- **Docker Engine with the buildx and compose plugins** (Docker 27 or newer for the standalone setup's IPv6
  network), **GNU make**, **git** and **bash**: enough to build and test. Go, Node and every other build tool run
  inside Docker. The procedures that follow need a few more programs on the machine itself:

  | For | Also needs |
  |---|---|
  | the standalone setup (Caddy) | `openssl` (the proxy secret) |
  | the nginx setup (`deploy/install.sh`) | `nginx`, `certbot`, `curl`, `openssl`, coreutils |
  | nightly backups and restores | `systemd`, `rsync`, `jq`, `flock`; the AWS CLI (`aws`) for the off-site copy to S3 |
  | `make smoke` | `curl`, `python3` |
  | `make deploy-test` | `nginx`, `openssl`, `curl`, `python3` |
- **A domain name** whose DNS `A` (and `AAAA`, if the machine has IPv6) record points at the machine, optionally a
  second name for the English address, and **ports 80 and 443 reachable from the internet** so that Let's Encrypt
  can issue the certificate. The site works only over HTTPS: its cookie is `Secure` and its links start with
  `https://`, so a plain-HTTP or LAN-only installation is not possible.
- **Memory and processor:** the build container is limited to 4 GB, the running site to 768 MB (plus 256 MB for
  Caddy in the standalone setup). A machine with 4 GB of RAM or more and 2 CPU cores is enough. Building is the
  heavy part: every build runs the full test gates (below). On 2 cores they take about 15 minutes once the base
  images and packages are in the builder's cache (the first build also downloads and compiles those): about 5
  minutes of frontend tests, then about 8 of race-enabled Go tests, one after the other so that their
  time-measuring checks do not compete for the same cores. Other heavy work on the
  machine at the same time makes a build slower and can make a time-measuring check fail; run the build again
  when the machine is quiet. A rebuild whose sources did not change is quick (cached).
- **Disk:** every build first checks for 4 GB free on `/`; the build cache of the project's own builder stays
  around 3 GB. The site's data folder may hold at most 1.5 GB by default, and the site stops writing when less
  than 2 GB stay free on its disk. Backups need room for 14 nightly bundles (small: the tree, accounts and
  history; photos are hard-linked, not copied). Plan for about 10 GB free.
- **Internet access during a build**: base images, npm and Go modules, and the vulnerability databases the build
  checks against are downloaded. There is no prebuilt image; every installation builds its own from source.

## Quick start A: a machine with nothing on ports 80 and 443

The standalone setup, `compose.standalone.yaml`, runs the site together with a bundled Caddy that gets the
certificate by itself and is the only way in; the application publishes no port at all.

```
git clone <this repository> familytree && cd familytree
make builder                 # the project's own buildx builder (once)
make image                   # builds and tests everything; takes a while on a small machine

# Host folders and settings, as root:
sudo install -d -m 0711 /etc/familytree
sudo install -d -m 0700 /srv/familytree
sudo install -d -m 0700 -o 65532 -g 65532 /srv/familytree/data
sudo install -d -m 0700 /srv/familytree/backups
sudo install -m 0644 deploy/site.env.example /etc/familytree/site.env
sudo editor /etc/familytree/site.env          # your names and time zone (comments in the file)
sudo sh -c 'umask 077; printf "FT_PROXY_SECRET=%s\n" "$(openssl rand -hex 32)" > /etc/familytree/proxy.env'

sudo docker compose -f compose.standalone.yaml config -q     # must pass before the first `up`
sudo docker compose -f compose.standalone.yaml up -d
sudo docker compose -f compose.standalone.yaml ps            # familytree must become "healthy"
```

In `site.env`, `FT_HOST` is the site's address; for a site with one name, leave `FT_ALIAS_HOST` empty and list
only `FT_HOST` in `FT_HOSTS`. The header of `compose.standalone.yaml` has the details, including a trial run on
other ports with Caddy's own local certificate authority. Then: [the first administrator](#the-first-administrator).

## Quick start B: a machine that already runs nginx with certbot

`deploy/install.sh` adds this site to an existing nginx (Debian/Ubuntu layout: `sites-available`,
`sites-enabled`, `conf.d`, `snippets`) and gets a Let's Encrypt certificate with certbot's webroot method. It only
adds files of its own, never edits another site's, tests `nginx -t` before every reload and rolls its own change
back if anything fails. Every stage is safe to repeat; `sudo deploy/install.sh` alone prints the full description.

```
git clone <this repository> familytree && cd familytree
make builder && make image

sudo FT_HOST=csaladfa.example.org FT_ALIAS_HOST=family.example.org FT_TZ=Europe/Budapest deploy/install.sh dirs
sudo deploy/install.sh secret         # the proxy secret shared by nginx and the app

sudo docker compose config -q && sudo docker compose up -d
sudo docker compose ps                # familytree must become "healthy"

sudo deploy/install.sh nginx-http     # the :80 server with the ACME path
sudo deploy/install.sh cert           # the certificate (a dry run first); FT_LE_EMAIL=... on a host without a certbot account
sudo deploy/install.sh nginx-https    # the full site on :443
sudo deploy/install.sh status         # a report of everything above; changes nothing
```

For a site with one name, leave out `FT_ALIAS_HOST`. With it, `family.example.org` answers with a redirect to
`csaladfa.example.org` that opens the site in English. `dirs` writes the names and the time zone to
`/etc/familytree/site.env`; every later stage reads them from there. If the same nginx serves other sites, the
installer can run a check of them before and after each change (the "other-sites hook", described in the
installer's header and in [`docs/OPERATIONS.md`](docs/OPERATIONS.md#a-machine-that-already-runs-nginx)).

## The first administrator

A new site has no accounts, and nothing on the website can create one. The first administrator's link comes from
the command line, inside the running container (this works the same in both setups):

```
sudo docker exec familytree /familytree admin invite --name "Kovács Géza"
```

It prints a link such as `https://csaladfa.example.org/join#…`. Open it on your own device and press the big
button: the device is signed in and the link is cleared from the address bar. The site then asks you to set the
admin password (15 characters or more; do it in the same sitting, the link allows it for 24 hours after it was
first opened). After that the tree is empty: choose **"Start with yourself"** (you become the first person) or
load a GEDCOM file or an export of this site in the admin area. Invite the relatives from the admin area; make a
second administrator soon, so that the two of you can help each other without a shell. Lost devices, forgotten
passwords and expired links: [`docs/OPERATIONS.md`](docs/OPERATIONS.md#lost-admin-access).

## Importing an existing family tree (GEDCOM)

A tree kept in another program (Gramps, webtrees, MyHeritage, Ancestry, RootsMagic, Family Tree Maker, …) can be
the start of the site. An import **replaces the whole tree**; it never merges two files.

1. **Export a GEDCOM 5.5 or 5.5.1 file** (`.ged`) from the other program. The site reads UTF-8, UTF-16, ANSEL,
   Windows-1250, Windows-1252 and ISO-8859-2; UTF-8 and UTF-16 are recognised whatever the header says. A file in
   a DOS or Macintosh code page is refused, and in other 8-bit files some accents can come out wrong, so export
   UTF-8 if the program offers it. GEDCOM 7 is refused: choose 5.5.1 when exporting.
2. **Open the import.** Only an administrator can import, with the admin password entered (it holds for 30
   minutes on that device). A new, empty tree offers **"Load a family tree from a file"** beside **"Start with
   yourself"**; at any time it is under **Administration › Import and export › Load from a file (import)**, at
   `https://csaladfa.example.org/admin/import` (Administration opens from **About this family tree › Open the
   administration**). The Hungarian interface has the same screens and buttons in Hungarian.
3. **Choose a file, then press "Analyse".** Nothing changes yet. The site lists people and families, other records
   (sources, notes and the like: kept as they are, as are tags the site does not show), the program and GEDCOM
   version, the character set, what it converts or mends while loading (for example people who get a permanent
   id, links pointing nowhere removed, links written on one side completed), warnings, and how many people and
   families of the current tree would be replaced. A file whose family links contradict each other (someone their
   own ancestor) is refused with the reasons.
4. **Press "Load", then "Yes, load it"**, within 30 minutes of the analysis. First the site saves the current tree
   as a saved state ("Before a file was loaded"; the newest 20 states saved before a load, restore, take-back,
   repair or large change, or by hand, are kept). To go back, press **"Back to the state before the load"**, or
   later **History › Saved states › "Restore this state"**; changes made since the load are taken back too.
5. **Check the accounts.** Accounts stay. One stays linked to its person when the file holds that person with the
   same `_UID` (a file exported from this site does); otherwise its page says the person is no longer in the tree:
   set **"Who is this in the tree?"** again on the account (Home opens at that person).

**Photos.** A GEDCOM file brings no pictures. Only a ZIP downloaded from this site (**"Download the tree and photos
(ZIP)"**) carries them: `tree.ged` plus `media/<sha256>.jpg` JPEG files, stored uncompressed, nothing else.
Photos of this site that the file refers to, but that are neither in the ZIP nor on the site, are counted as
"Found nowhere": the person keeps the reference and no picture is shown. Picture links written by other programs
stay in the file but show no picture: add those pictures on each person's page with **"Add photo"** afterwards.

**Limits.** A GEDCOM file at most 20 MiB, a ZIP at most 32 MiB with its photos; at most 200,000 records and one
million lines, also after conversion, and no line longer than 64 KiB or deeper than level 32. A larger photo
collection can only move with the whole site (backup bundle and photo copies; see
[Restoring, moving, uninstalling](#restoring-moving-uninstalling)).

**And back.** **Administration › Import and export › "Download the tree (GEDCOM)"** gives a GEDCOM 5.5.1 UTF-8
file for any other program at any time (no photos; the ZIP button includes them). Details:
[`docs/OPERATIONS.md`](docs/OPERATIONS.md#moving-the-tree-export-and-import), [`docs/API.md`](docs/API.md#import).

## Configuration

The application reads its settings from the environment. With the shipped compose files they come from two host
files: `/etc/familytree/site.env` (the site's names and time zone; not secret, root `0644`; example
`deploy/site.env.example`) and `/etc/familytree/proxy.env` (the proxy secret; root `0600`).

| Setting | Meaning | Default | Where it is set |
|---|---|---|---|
| `FT_PROXY_SECRET` | Hex string, at least 32 digits, that the reverse proxy sends as `X-FT-Proxy-Secret`. A request without it gets `403`. Never logged. | required | `proxy.env` (`install.sh secret`, or by hand) |
| `FT_HOSTS` | Comma-separated host names the site answers to, the site's own name first. Any other `Host` gets `421`. | required | `site.env` |
| `FT_PUBLIC_URL` | The site's origin, used in invitation links; must be `https://` and one of `FT_HOSTS`. | `https://<first host>` | `site.env` |
| `TZ` | Time zone of the process (the times in its log). Stored times are always UTC, and the page shows each visitor's own zone. | UTC in the image | `site.env` (`install.sh dirs` from `FT_TZ`) |
| `FT_HOST`, `FT_ALIAS_HOST` | The site's name and the optional English forwarding name, for the installer and Caddy. The application ignores them. | none | `site.env` |
| `FT_DATA_DIR` | The data folder inside the container. | `/data` | compose file (bind mount of `/srv/familytree/data`) |
| `FT_LISTEN` | Listen address inside the container. | `:8080` | not set |
| `FT_QUOTA_MB` | Most the data folder may hold, in MiB; each sub-folder has its share (photos 60 %). At least 4. | `1500` | compose override (see below) |
| `FT_MIN_FREE_MB` | Free space that must stay on the data folder's disk, in MiB. Below it nothing is written and `/healthz` answers `503`. `0` switches the floor off (tests only). | `2048` | compose override |
| `FT_CONTROL_SOCKET` | Unix socket of the local control channel that `familytree admin …` and `familytree backup` use. | `/tmp/familytree/control.sock` | not set |
| `GOMEMLIMIT` | Soft memory limit of the Go runtime, below the container's 768 MB. | `600MiB` | compose file |

`deploy/install.sh dirs` rewrites `site.env` from its own settings, so do not add other lines to it on a machine
set up with the installer. Settings the installer does not write go into a `compose.override.yaml` next to
`compose.yaml` (Docker Compose reads it by itself; with the standalone file, add `-f compose.override.yaml` after
`-f compose.standalone.yaml`):

```yaml
services:
  familytree:
    environment:
      FT_QUOTA_MB: "3000"
```

Settings of the installer and the standalone setup (environment of the command, not of the application):

| Setting | Used by | Meaning | Default |
|---|---|---|---|
| `FT_HOST`, `FT_ALIAS_HOST` | `install.sh dirs` | The site's name (required the first time) and the optional English name | from `site.env` |
| `FT_TZ` | `install.sh dirs` | The application's time zone, written to `site.env` as `TZ` | the one in `site.env`, else `/etc/timezone`, else `UTC` |
| `FT_LE_EMAIL` | `install.sh cert` | Address for a new Let's Encrypt account, only on a host without a certbot account | none |
| `FT_ACME_WEBROOT` | `install.sh` | certbot's webroot | `/var/www/letsencrypt` |
| `FT_UPSTREAM` | `install.sh` | Where nginx finds the container | `127.0.0.1:8787` |
| `FT_NGINX_DIR`, `FT_NGINX_USER`, `FT_NGINX_GROUP` | `install.sh` | nginx's folder and worker user and group | `/etc/nginx`, from `nginx.conf` |
| `FT_OTHER_SITES_CHECK` | `install.sh` | A script that checks the other sites of the same nginx | `deploy/check-other-sites.sh` if you write one (not in the repository; see [docs/OPERATIONS.md](docs/OPERATIONS.md#a-machine-that-already-runs-nginx)) |
| `FT_ROTATE=1`, `FT_FORCE_HTTP=1` | `install.sh secret`, `nginx-http` | Make a new proxy secret; go back from the https to the http vhost | off |
| `FT_MIN_FREE_GB` | `install.sh` | Refuse to run with less free space on `/` | `4` |
| `FT_HTTP_PORT`, `FT_HTTPS_PORT` | `compose.standalone.yaml` | Host ports Caddy is published on | `80`, `443` |
| `FT_CADDY_TLS` | `compose.standalone.yaml` | `acme` (Let's Encrypt) or `internal` (Caddy's own local CA, for a trial) | `acme` |
| `FT_ETC_DIR`, `FT_SRV_DIR`, `FT_CONTAINER` | `compose.standalone.yaml` | Folder of `site.env` and `proxy.env`; folder holding `data/`; container name | `/etc/familytree`, `/srv/familytree`, `familytree` |
| `FT_IPV6` | `compose.standalone.yaml` | IPv6 on the project network (keeps IPv6 visitors' own addresses); `false` only where the kernel has no IPv6 | `true` |
| `FT_SRV_DIR`, `FT_CONTAINER`, `FT_BACKUP_KEEP`, `FT_BACKUP_ENV` | `familytree-backup.sh` | Folder holding `data/` and `backups/`; container name; bundles kept; the S3 settings file | `/srv/familytree`, `familytree`, `14`, `/etc/familytree/backup.env` |

## Backups

`deploy/backup/` holds a nightly job: a systemd timer at 01:30 UTC runs a script that asks the running server for
one consistent bundle (tree, accounts, journal, snapshots, audit log), checks it, keeps the newest 14 in
`/srv/familytree/backups/bundles/`, keeps hard-linked copies of the photos in `backups/photos/`, saves the running
image in `backups/image/`, and tells the server the outcome. `/healthz` turns `503` (and the admin area shows a
warning) when the last good run is older than 48 hours, so install the timer within two days of the first start.

```
sudo deploy/backup/install-backup.sh install     # install and enable the timer
sudo deploy/backup/install-backup.sh run         # one run now, with its log
sudo deploy/backup/install-backup.sh status      # timer, last run, what is kept
```

The job needs `rsync` and `jq` on the host. Without more, the copies stay on the same machine: they protect against
mistakes and a damaged data folder, **not against losing the disk or the machine**. For an off-site copy, create
`/etc/familytree/backup.env` (root `0600`; example `deploy/backup.env.example`) with an S3 bucket and a key limited
to it (`deploy/backup/s3-user-policy.json`), and install the `aws` command-line tool; or copy
`/srv/familytree/backups` elsewhere yourself. The recipe for the bucket, and restoring from either kind of copy:
[`docs/OPERATIONS.md`](docs/OPERATIONS.md#backups).

## Upgrading

```
sudo deploy/backup/install-backup.sh run       # a fresh backup first (if the timer is installed)
git pull
make image                                     # builds familytree:<commit> and moves familytree:current
sudo docker compose config -q && sudo docker compose up -d     # standalone: add -f compose.standalone.yaml
sudo docker compose ps                         # healthy again
```

`up -d` replaces the running container; never `docker compose stop` it first. The data folder is read by the new
version as it is. If the release changed files under `deploy/`, `sudo deploy/install.sh status` reports the
installed nginx files that differ (`nginx-https` installs them) and `install-backup.sh install` refreshes the
backup job. Going back to an older image is `docker tag familytree:<older commit> familytree:current` and the same
`up -d`, unless the newer version already wrote data the older one cannot read (the log says so).

**The test gates.** `make image` cannot produce an image unless every check passes for exactly the sources being
built:

| Gate | What it runs |
|---|---|
| `web-check` | `svelte-check` (TypeScript; also proves both message catalogues have the same keys), `eslint`, `prettier --check`, `vitest`, `npm audit --omit=dev` at any severity |
| `go-test` | `gofmt -l`, `go vet`, `go test -race ./...` with the real frontend build embedded |
| `go-cooldown` | every Go module and the pinned `govulncheck` were published before `GO_BEFORE` |
| `vuln` | `govulncheck ./...` against today's Go vulnerability database |
| `ged-validate` | an independent GEDCOM 5.5.1 validator reads what the tree engine writes |

A build that worked last month can therefore fail today: a new advisory for a dependency the page ships
(`npm audit`) or for Go code the server actually calls (`govulncheck`) stops it. The running site is not affected:
`familytree:current` moves only after a successful build. To get past it, update the dependency named in the
report: pull a newer version of this repository if one exists; otherwise, for a Go module, raise its version in
`go.mod` and run `make tidy` (a version newer than the cooldown date is named in
`GO_COOLDOWN_ALLOW='module@version'`, on the command line of every build or in the `Makefile`), then
`make go-notices`, which rewrites the licence list of the Go side (`web/notices/go-modules.txt`) to match;
for the Go toolchain, update the pinned `golang` image in the `Dockerfile` and the `go` line of `go.mod`, then
`make go-notices` as well; for an npm package, raise its version in
`web/package.json` and run `make web-lock NPM_BEFORE=<a date at least seven days ago>`. Then `make test`. There is
no switch to build without the gates.

## Restoring, moving, uninstalling

All three are step-by-step procedures in [`docs/OPERATIONS.md`](docs/OPERATIONS.md): restoring onto a new machine
from a local bundle or from S3 (including the saved image, so the source is not needed), moving a running site to
another machine, and removing everything the installation added. In short: a backup bundle plus the photo copies
is the whole site; `familytree restore-check` proves a restored folder before the server is started on it.

## Security notes

- **Roles.** A *viewer* reads. An *editor* (the default for an invited relative) changes the tree and adds photos,
  takes back only their own latest change, and deletes only people they added themselves within the last 24 hours.
  An *administrator* does everything else (accounts, links, import and export, history and revert, snapshots, the
  trash) after entering the admin password, which opens the admin work for 30 minutes on that device. Without it
  an administrator has an editor's rights.
- **Links are keys.** Whoever has a relative's link can sign in as that person, with that person's rights, for 180
  days, on several devices; an administrator's link works for 30 days until its first use, then on at most three
  devices within 24 hours. Send links privately; an administrator can end a link or sign a device out at any time.
  Tokens are stored only as hashes and are never logged.
- **Whoever can run `docker exec` on the machine controls the site.** The `familytree admin` commands talk to the
  server over a unix socket inside the container, never over the network.
- **The proxy secret, and why the application refuses direct connections.** The reverse proxy adds a secret header
  to every request; the application answers `403` to a request without it and `421` to a host name that is not
  its own. So nothing reaches the application except through the proxy, which holds the TLS certificate, sets HSTS
  and enforces the body limits. A local process or another site on the same machine that connects to the
  loopback port gets nothing, and neither does a request for a host name that is not the site's (DNS rebinding,
  a misdirected proxy). The secret lives in root-only files and in the
  container's environment, and is never printed or logged.
- **Cross-site requests.** Every change needs a custom header, an exact `Content-Type` and the site's own `Origin`;
  the session cookie is `__Host-`, `HttpOnly`, `Secure` and `SameSite=Lax`. Another site under the same
  registrable domain is treated as hostile.
- **Photos** are decoded in a separate short-lived process with a memory limit and re-encoded as plain JPEG; all
  metadata (GPS position included) is dropped and the original is not kept.
- **What is public.** The join page, the static files and a detail-free `/healthz`. Names never travel in a URL
  (search is a POST, people are addressed by id). The host names appear in public certificate logs.

## Developing

```
cmd/familytree/      the binary: serve | healthcheck | version | admin … | backup … | restore-check | decode
internal/gedcom/     GEDCOM parser and writer, value encoder, character sets, dates, names
internal/tree/       the tree: relationship operations, validation, journal and undo, snapshots, import/export
internal/store/      confined atomic file I/O, JSON state, JSONL logs, quota and free-space floor
internal/auth/       invitations, sessions, admin password, roles, rate limits
internal/media/      photo pipeline: decoding child process, orientation, thumbnails, trash
internal/httpd/      routes, middleware (proxy secret, host allow-list, security headers, CSRF), handlers
internal/backup/     backup bundles, their check, the record of the host's runs, restore-check
internal/control/    the unix-socket control channel of `familytree admin …` and `familytree backup`
internal/config/     settings from the environment, validated at start
internal/i18n/       hu.json + en.json: the one message catalogue of server and page
internal/webui/      the built page, embedded into the binary
internal/buildinfo/  version string set at link time
web/                 Svelte 5 + Vite + TypeScript page; web/e2e: Playwright browser tests
tools/               fixturegen (deterministic sample trees), gedvalidate (strict GEDCOM validation for tests)
testdata/            GEDCOM corpus and generated fixtures
deploy/              nginx templates and install.sh, caddy/Caddyfile, backup job, example env files, 50x page
scripts/             smoke.sh (tests a built image), check-context.sh (what reaches the build context)
compose.yaml         the site behind an existing nginx
compose.standalone.yaml   the site with the bundled Caddy
Dockerfile           toolchain, gates and runtime image (multi-stage)
Makefile             the entry point for building, testing and formatting (`make help`)
```

Every step runs inside a buildx builder of the project's own, `familytree` (`make builder` creates it), so the
default builder's cache and other images on the machine are never used or evicted; `docker buildx rm familytree`
removes the project's whole build cache. Every target first checks the free space on `/`: at least 4 GB, or
more with `make … MIN_FREE_GB=8` on the command line (not taken from the environment; a floor under 4 also needs
`ALLOW_LOW_DISK=1`).

```
make help                 all targets
make test                 everything the image build gates on (always re-runs)
make go-test PKG=./internal/httpd ARGS='-run TestHealthz -v'
make web-check            frontend checks only; make web-unit FILTER=src/lib/tree for some vitest files
make e2e SPEC=join PROJECT=phone      browser tests against the real binary; results in out/e2e/
make fmt                  gofmt + prettier, written back
make image                familytree:<commit> and familytree:current
make smoke                runs familytree:current on a spare loopback port and checks it (leaves the site alone)
make deploy-test          deploy/install.sh in an unprivileged sandbox (needs nginx, openssl, curl, python3)
make caddy-check          caddy validate of deploy/caddy/Caddyfile
make go-notices           web/notices/go-modules.txt (licences of the Go side) rewritten from go.mod
```

Rules the code keeps:

- **Every user-visible text** lives in `internal/i18n/hu.json` and `en.json`, flat `"dotted.key": "text"`, the
  same keys in both (the build fails otherwise). Go and the page use the same files; Hungarian is written as
  Hungarian, not translated word for word.
- **Dependencies.** Go: the standard library plus `golang.org/x/crypto`, `x/image` and `x/text`. The page: exact
  versions in `web/package.json`, locked in `web/package-lock.json`, installed with `npm ci --ignore-scripts`. A
  release-age cooldown applies to both: nothing published on or after `NPM_BEFORE` / `GO_BEFORE` (set in the
  `Makefile`) is taken, apart from the exceptions named in `NPM_COOLDOWN_ALLOW` / `GO_COOLDOWN_ALLOW`. Base images
  are pinned by version and digest.
- **Strict CSP.** No inline script or style, no `{@html}`, no CDN, no service worker; tests check the built page.
- **No secrets in the build.** `.dockerignore` keeps `.env` files out at any depth (`make context-check` proves it).
- **Tests ship with the code**, and the people in them are invented.

## Licence

MIT, see [`LICENSE`](LICENSE). The packages bundled into the page and the Go modules compiled into the server
keep their own licences; the build lists them all in `THIRD-PARTY-NOTICES.txt`, linked from the site's About page.

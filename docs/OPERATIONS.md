# Operations

How to install and run the site, and what to do when something is wrong. Written for whoever has a root shell
on the machine that runs it. The short version of the installation is in the [README](../README.md); this file has
the details, and everything that comes later, in this order: installing, the first admin link, day-to-day
administration, backups, restoring, moving, upgrading, uninstalling, watching the site, and troubleshooting (lost admin access, the
read-only state, account data and health checks).

Conventions:

- Commands are run in the repository root (where `compose.yaml` is), as a user who may use `sudo`.
- The site runs from one of two compose files: `compose.yaml` behind an nginx that the machine already runs, or
  `compose.standalone.yaml` with the bundled Caddy. `docker compose` commands below are written for `compose.yaml`;
  **with the standalone setup add `-f compose.standalone.yaml`** to each of them (right after `docker compose`).
  Commands that talk to the container directly (`docker exec familytree …`, `docker logs familytree`) are the same
  in both setups.
- `sudo` is needed for `docker compose` because it reads the root-only `/etc/familytree/proxy.env`.
- Host paths: settings in `/etc/familytree/`, data in `/srv/familytree/data` (`/data` in the container), backups in
  `/srv/familytree/backups`. The standalone setup can move the first two (`FT_ETC_DIR`, `FT_SRV_DIR`; see its
  header), and the backup job takes `FT_SRV_DIR` too; the examples use the defaults.
- The server logs to standard error: `sudo docker logs familytree 2>&1 | grep …`.
- Examples use the names `csaladfa.example.org` (the site) and `family.example.org` (the optional English
  address), and invented people.

The `familytree admin` commands used throughout are described once, under
[The admin commands](#the-admin-commands).

## Installing

Both setups need the image first:

```
make builder        # once: the project's own buildx builder
make image          # builds familytree:<commit> and familytree:current; every test gate must pass
```

and two host files and a folder that compose reads (it stops with an error if one is missing):

| File | Holds | Owner, mode |
|---|---|---|
| `/etc/familytree/site.env` | `FT_HOST`, `FT_ALIAS_HOST`, `FT_HOSTS`, `FT_PUBLIC_URL`, `TZ` (example: `deploy/site.env.example`) | root, `0644`: not secret |
| `/etc/familytree/proxy.env` | `FT_PROXY_SECRET=<64 hex digits>` | root, `0600` |
| `/srv/familytree/data` | the data folder | `65532:65532`, `0700` |

**Before every `up`, `sudo docker compose config -q` must pass.** It fails, and changes nothing, when `site.env`
or `proxy.env` is missing or unreadable. `up -d` checks the same and leaves a running container alone when it
fails; a `docker compose stop` beforehand would succeed and leave the site down. So the way to start or update
is always:

```
sudo docker compose config -q && sudo docker compose up -d
```

and after a change of `site.env` or `proxy.env` the same with `up -d --force-recreate`.

### A machine that already runs nginx

`deploy/install.sh` adds the site to an existing nginx with the Debian/Ubuntu layout and gets the certificate with
certbot (webroot method). Its header (`sudo deploy/install.sh` with no stage prints it) describes every stage and
setting. In order:

1. **`dirs`** creates `/srv/familytree` (with `data/` and `backups/`), `/etc/familytree` (with `www/`, the
   "site is restarting" page, and `site.env`), the nginx log folder and the ACME webroot. The first run needs the
   site's names; later stages read them from `site.env`:

   ```
   sudo FT_HOST=csaladfa.example.org FT_ALIAS_HOST=family.example.org FT_TZ=Europe/Budapest deploy/install.sh dirs
   ```

   `FT_ALIAS_HOST` is optional (leave it out for a site with one name). `FT_TZ` is the application's time zone;
   without it the one in `site.env` is kept, else the machine's `/etc/timezone`, else UTC; the stage says which
   one it took, loudly when it had to guess.
2. **`secret`** generates the proxy secret once into `/etc/familytree/proxy.env` (for compose) and
   `/etc/familytree/nginx-proxy-secret.conf` (for nginx), both root `0600`. It is never printed.
   `sudo FT_ROTATE=1 deploy/install.sh secret` makes a new one; recreate the container afterwards.
3. **The container:** `sudo docker compose config -q && sudo docker compose up -d`, then
   `sudo docker compose ps` until `familytree` is `healthy`. It listens on `127.0.0.1:8787` only.
4. **`nginx-http`** installs `conf.d/30-familytree.conf`, the `snippets/familytree-*.conf` files and a `:80`
   server for the site's names with the ACME path and a redirect to HTTPS.
5. **`cert`** asks Let's Encrypt for one certificate (`--cert-name familytree`) for the site's names, after a dry
   run. On a host where certbot has no account yet, give `FT_LE_EMAIL=<address>`. Renewal is certbot's own timer;
   the certificate gets a hook that reloads nginx unless the host already has one.
6. **`nginx-https`** installs the full site: the `:443` server (TLS, HSTS, the proxy secret header, body limits,
   the join rate limit), and the English address's redirect when there is one.
7. **`status`** reports all of the above and changes nothing. Run it whenever in doubt.

Every stage that changes nginx runs `nginx -t` before touching anything and after writing, reloads, and rolls its
own change back if the test or the reload fails. The installer writes only files that do not exist yet or that
carry its `familytree-managed` marker, and never edits `nginx.conf` or another site's files.

**Other sites on the same nginx.** If the nginx serves other sites, give the installer a script that requests each
of them and exits non-zero when one answers differently from before: `deploy/check-other-sites.sh` (executable;
not part of the repository) or any path in `FT_OTHER_SITES_CHECK`. It runs before and after every nginx change,
and a difference afterwards rolls the change back. Without one the installer says so in one line and relies on
`nginx -t` and its server-name conflict check. Once `dirs` has seen a hook it writes
`/etc/familytree/other-sites-required`, and from then on the nginx stages refuse to run without a usable hook;
delete that file by hand only when the machine no longer serves other sites.

`deploy/install.sh render <empty folder>` writes the nginx files as they would be installed, without root and
without touching anything else, for a look before installing (with `FT_HOST`, and `FT_ALIAS_HOST` if wanted, in
its environment when there is no `site.env` yet).

### A machine with nothing on ports 80 and 443

`compose.standalone.yaml` runs the site with a bundled Caddy (`deploy/caddy/Caddyfile`), which gets and renews
the certificate by itself, redirects HTTP to HTTPS, adds the proxy secret header and is the only way in: the
application publishes no port. `deploy/install.sh` is not used; the host files are made by hand, as root:

```
sudo install -d -m 0711 /etc/familytree
sudo install -d -m 0700 /srv/familytree
sudo install -d -m 0700 -o 65532 -g 65532 /srv/familytree/data
sudo install -d -m 0700 /srv/familytree/backups
sudo install -m 0644 deploy/site.env.example /etc/familytree/site.env
sudo editor /etc/familytree/site.env
sudo sh -c 'umask 077; printf "FT_PROXY_SECRET=%s\n" "$(openssl rand -hex 32)" > /etc/familytree/proxy.env'

sudo docker compose -f compose.standalone.yaml config -q && sudo docker compose -f compose.standalone.yaml up -d
sudo docker compose -f compose.standalone.yaml ps
sudo docker logs familytree-caddy 2>&1 | grep -i certificate    # Caddy getting the certificate
```

Keep the five lines of `site.env` consistent: `FT_HOSTS` is `FT_HOST`, followed by `FT_ALIAS_HOST` when that is
set; `FT_PUBLIC_URL` is `https://` + `FT_HOST`. The DNS records of both names must point at the machine and ports
80 and 443 must be reachable from the internet before the first start, or Caddy cannot get the certificate.

How it differs from the nginx setup:

- **No join rate limit in front of the application.** Stock Caddy has no rate limiter (it would need a plug-in and
  a custom build), so only the application's own limit applies: 10 presses of the join button at once, then one
  every 10 seconds, per address. Invitation tokens are random 256-bit values, so guessing is hopeless either way.
- **No cap on parallel large uploads.** nginx buffers uploads and imports to disk and allows 4 at once per address
  and 8 in all; Caddy streams them to the application, which accepts them only from signed-in editors, with its
  own per-account upload limit.
- **IPv6.** The application tells visitors apart by their address (sign-in limits, the device list), and here
  only Caddy sees it. The project network therefore has IPv6 (`FT_IPV6`, default `true`; Docker 27 or newer):
  without it Docker would hand every IPv6 connection to Caddy over IPv4, and all IPv6 visitors would arrive as
  one address. Only on a machine whose kernel has IPv6 switched off set `FT_IPV6=false`. A network made before
  the setting changed is not changed in place: `down`, then `up -d`.
- **The certificates live in the `caddy-data` volume.** `docker compose … down` keeps it; `down -v` deletes it, and
  Let's Encrypt limits how often the same certificate can be issued again.
- **A trial run** next to a live installation, on other ports and with Caddy's own local CA, is described in the
  header of `compose.standalone.yaml` (`-p` with a project name of its own, `FT_HTTP_PORT`, `FT_HTTPS_PORT`,
  `FT_CADDY_TLS=internal`, `FT_ETC_DIR`, `FT_SRV_DIR`, `FT_CONTAINER`).

`make caddy-check` validates the Caddyfile with the pinned Caddy image, with and without an English address.

### The first start

A good first start logs, among other lines (`sudo docker logs familytree 2>&1`):

```
level=INFO msg="tree opened" state=empty rev=… people=0 families=0
level=INFO msg="control channel open" socket=/tmp/familytree/control.sock
level=INFO msg="familytree starting" version=… listen=[::]:8080 hosts="[csaladfa.example.org family.example.org]" public_url=https://csaladfa.example.org data_dir=/data
```

If the container restarts over and over, the log says why. The usual reasons:
- `cannot open the data folder`: `/srv/familytree/data` is missing or not owned by `65532:65532` with mode `0700`
  (`sudo deploy/install.sh dirs` creates it).
- `invalid configuration`: a setting in `/etc/familytree/site.env` or `proxy.env`; the line names it.
- `another familytree process is already using the data folder`: two containers on one data folder.

**The site has no accounts yet.** Nobody can sign in, and nothing on the website can change that: the first
administrator comes from the command line: [Getting the first admin link](#getting-the-first-admin-link).

### Changing the site's names

The names are in `site.env`, and the application, the certificate and the reverse proxy must agree on them.

- **With nginx:** run `dirs` with the new names (all of them: leaving out `FT_ALIAS_HOST` removes the English
  address), recreate the container, then the three nginx stages:

  ```
  sudo FT_HOST=familyhistory.example.org FT_ALIAS_HOST=csaladfa.example.org deploy/install.sh dirs
  sudo docker compose config -q && sudo docker compose up -d --force-recreate
  sudo deploy/install.sh nginx-http
  sudo deploy/install.sh cert
  sudo deploy/install.sh nginx-https
  ```

  Every later stage refuses to run while `FT_HOST` or `FT_ALIAS_HOST` in its environment differ from `site.env`,
  so the container and nginx cannot drift apart.
- **Standalone:** edit `site.env` (the five lines consistent), then
  `sudo docker compose -f compose.standalone.yaml config -q && sudo docker compose -f compose.standalone.yaml up -d --force-recreate`.
  Caddy gets a certificate for the new names by itself.

Links already sent contain the old name. They keep working when the old name stays as the English address (as in
the example: it forwards to the new name); otherwise make new ones. Devices signed in under the old name must sign in again: the session cookie
belongs to one host name.

## Getting the first admin link

This is the same in both setups: the command runs inside the container.

```
sudo docker exec familytree /familytree admin invite --name "Kovács Géza"
```

`--name` is the administrator's display name (what the others see in "Last change: …"); without it the account is
called "Adminisztrátor" and can be renamed later (`POST /api/admin/accounts/{id}`). `--lang en` makes the account English; the
default is Hungarian.

The command prints what it did and the link:

```
This is a new site. The first administrator account has been created:

  a829fb78160  Kovács Géza

The line that starts with https:// is the sign-in link. Open it on the administrator's own device
by 2027-01-12 09:00 UTC; it signs in up to 3 devices within 24 hours of its first use.
Whoever has the link is this administrator: pass it on privately, and nowhere it could be logged.
After signing in, the site asks this administrator to set the admin password (15 characters or more).

https://csaladfa.example.org/join#Example_Token-0123456789abcdefghijklmnopqrs
```

- The link is the only line on standard output (the explanation is on standard error), so
  `link="$(sudo docker exec familytree /familytree admin invite)"` captures just the link. Run without a terminal
  (plain `docker exec`, without `-t`), the link line may be shown before the explanation instead of after it.
- The address in the link is `FT_PUBLIC_URL` from `/etc/familytree/site.env`, whatever name the server was reached
  by.
- The link is a key. It is not stored anywhere (the server keeps only a hash) and is not written to any log; do
  not paste it into a ticket, a chat with a bot, or a shell history. If it leaks before it is used, run the
  command again: the new link replaces the old one.
- Then, in the browser: open the link → press the button → set the admin password → "start with yourself", or load
  a family tree file in the admin area. Create a second administrator account soon: two administrators can help each
  other out of everything under [Lost admin access](#lost-admin-access) without anybody needing a shell.

Running the command again never creates a second "first administrator". Once an account exists it issues a new
link for the administrator there is.

## Day-to-day administration

The admin commands, moving a tree in and out, the photo store, the audit log, and the limits of the tree's
history. Most of the day-to-day work (accounts, invitations, devices, notices, history and revert, snapshots, the
trash, the storage meter) is done in the admin area of the website; this chapter is what happens around it.

### The admin commands

```
familytree admin invite [--account ID] [--name NAME] [--lang hu|en]
familytree admin family-link --account ID
familytree admin list [--all]
familytree admin reset-password --account ID
familytree admin help
```

Run them with `sudo docker exec familytree /familytree admin …`, in both setups (`docker compose exec familytree
/familytree admin …` does the same). They do not read or write the data folder themselves: the running server is the only writer of its
state, so the command asks the server and the server does the work.

- **How they reach the server.** Over a unix socket, `/tmp/familytree/control.sock`, inside the container's
  private in-memory `/tmp`. The server creates the folder for itself alone (mode `0700`), the socket has mode
  `0600`, and the server checks the user id of whoever connects. It is not a network port: nothing that comes
  through the reverse proxy, and nothing that connects to the application's port, can reach it, with or without
  the proxy secret. In practice "may use these commands" means "may run `docker exec` on the machine", which
  already means full control of the data.
- **At start** the server removes a socket file that an earlier, killed run left behind. It never takes over a
  socket that a live server answers on, and never removes a file that is not a socket.
- **If the socket cannot be opened** the site still starts (the family comes first) and the log has an ERROR line
  `the control channel could not be opened`. The commands then report that nothing answers.
- **`FT_CONTROL_SOCKET`** moves the socket (an absolute path; the folder must belong to the server's user alone).
  There is no reason to set it in the container.
- **What is logged.** The server log and the audit log record that a link was issued, for which account id, and by
  the command line. They never contain the link, the token or a display name.
- **Exit status**: 0 done; 1 it could not be done (the message says why); 2 the command line was not understood, or
  the command needs `--account` to know whom you mean.

### Moving the tree: export and import

The admin area's export (`GET /api/admin/export?format=zip`) is a ZIP of `tree.ged` and the photos it refers to
(`media/<sha256>.jpg`), streamed, named `csaladfa-<date>.zip`; never accounts, journal, settings or logs.
`?format=ged` is `tree.ged` alone, for another genealogy program. Every export is in the audit log (`tree-export`).

Importing that ZIP (or a GEDCOM file from Gramps, webtrees, MyHeritage, RootsMagic, Ancestry, …) on another
instance is two steps: `POST /api/admin/import` with the file as the body analyses it and changes nothing (counts,
character set, repairs, problems, what it would replace), `POST /api/admin/import/confirm` with the token carries it
out after a forced snapshot. Undo import: restore that snapshot. Limits: 20 MiB for a GEDCOM file, 32 MiB for a ZIP
(the reverse proxy lets 32 MB through); a larger family photo archive moves with the backup bundle and the media sync
instead (see "Backups"). GEDCOM 7 files are refused: export 5.5.1 from the other program.

An import and a photo upload never run at the same time (each needs a large part of the container's memory). The
import's analysis waits up to 2 minutes for an upload in progress, then answers "busy, try again". The
confirmation, a snapshot restore, a repair and the dry run of a revert wait at most 25 seconds and never change the
tree once 45 seconds of their request are over: they answer "busy, try again" with nothing changed, inside the 60
seconds the reverse proxy waits. Uploads wait for an import the same way.

Two instances hold the same family when a backup bundle of each, checked with `familytree restore-check` (see
[Checking a restored folder](#checking-a-restored-folder)), prints the same line, the hash of the tree's canonical
dump; `scripts/smoke.sh` does exactly this round trip (export from one container, import into a second scratch one,
compare).

### The photo store fills up with photos nobody was given

A photo uploaded but never added to anybody stays in `media/` for a day, then the hourly upkeep moves it to the
trash. One account may have at most 20 such photos (or 50 MB) from the last day; after that its uploads are refused
(`photo-unattached`) until it adds them to people. If `media/` is full of them anyway (several accounts, or a
leftover of a crash), the admin area's "remove unattached photos now" (`POST /api/admin/media/sweep`) moves every
photo nobody has to the trash at once, and "empty the trash" (`POST /api/admin/trash/purge` with `{"all": true}`)
deletes them; photos whose removal can still be undone, or that a kept snapshot needs, stay.

### The audit log

`logs/audit.jsonl` (rotated: nine files of 1 MB) holds what accounts and the command line did. What somebody who
is not signed in can cause (refused presses of the join button, requests from other sites) is in a small file of
its own, `logs/refused.jsonl` (two files of 256 kB), so that no flood of those can push anything out of the first.
The two share one run of entry numbers; `GET /api/admin/audit` shows them as one list.

### Known limits of the tree's history

- **A change over 1 MiB cannot be undone.** The journal keeps a change as the records it touched, before and after,
  in one line of at most 1 MiB. A larger change (an edit, a photo change or the deletion of a person whose record
  is over about half a megabyte: some 6,000 photos on one person, or a very long imported note; the deletion of a
  person with tens of thousands of photos) is saved, but journalled without its records, after a forced snapshot
  `…-forced-bulk.ged.gz` of the tree just before it. Nobody is offered "Visszavonás" for it, and a revert by account
  does not take it back. To take it back, restore that snapshot in the admin area (Snapshots); everything changed
  after it is taken back as well, so look at the history first. No family's own entries come near this size;
  it happens with imported files.
- **An import whose links run round loops can lose one-sided links.** An import completes a family link written on
  one side only, after checking that this makes nobody their own ancestor. That check searches only when the
  file's links (both sides counted) run round a loop through the link, and within a budget of 65,536 steps plus 16
  for every person and family. Once the budget is spent (thousands of one-sided links that all lead round the same
  loop), the remaining such links are removed and listed as "one-sided links that could not be completed". The
  result is a valid tree; compare the counts before confirming.

## Backups

### The nightly job

The nightly backup is a job on the machine, not inside the container. `deploy/backup/` holds it:
`familytree-backup.timer` starts `familytree-backup.service` at 01:30 UTC (`Persistent`: a run missed while the
machine was off happens at the next boot), which runs `/usr/local/sbin/familytree-backup` as root. It:

1. asks the running server for one consistent bundle (see [Taking a bundle](#taking-a-bundle)), checks it, and
   keeps the newest 14 in `/srv/familytree/backups/bundles/`;
2. copies the photos beside them into `backups/photos/media/` and `backups/photos/trash/` as hard links (a photo
   never changes once stored, so a link survives a delete or a lost data folder and costs no disk space), and drops
   copies that no kept bundle needs any more;
3. saves the running image to `backups/image/familytree-<id>.tar.gz` (the two newest are kept), so a restore needs
   neither the source nor a registry;
4. copies `bundles/`, `photos/` and `image/` to S3 when `/etc/familytree/backup.env` exists;
5. records the outcome in the server (see [Recording the outcome](#recording-the-outcome)).

It needs `docker`, `rsync`, `jq` and `flock` on the machine (and `aws` for the off-site copy), touches nothing
outside `/srv/familytree/backups`, stops when less than 1 GB is free there, and never deletes Docker images.

```
sudo deploy/backup/install-backup.sh install    # copy the script and the two units, enable the timer
sudo deploy/backup/install-backup.sh run        # one run now, and its log; must end with "done"
sudo deploy/backup/install-backup.sh status     # timer, last run, what is kept
sudo deploy/backup/install-backup.sh remove     # disable the timer, remove the three files (backups stay)
journalctl -u familytree-backup.service -n 40
```

Install it within 48 hours of the site's first start with a tree, or `/healthz` turns 503 (see
[When `/healthz` turns 503 because of the backup](#when-healthz-turns-503-because-of-the-backup)).

The script reads four settings from its environment: `FT_SRV_DIR` (default `/srv/familytree`), `FT_CONTAINER`
(`familytree`), `FT_BACKUP_KEEP` (`14`) and `FT_BACKUP_ENV` (`/etc/familytree/backup.env`). The service passes
none; to change one, add it with a drop-in (`sudo systemctl edit familytree-backup.service`, then
`[Service]` and `Environment=FT_BACKUP_KEEP=30`). `install-backup.sh status` always looks in `/srv/familytree`.

**A local-only backup** (no `backup.env`; the log says `local backup only`) protects against mistakes in the tree,
a damaged data folder and a bad upgrade. It does **not** protect against losing the disk, the machine, or access
to it, nor against anybody who can become root there: the copies sit on the same disk. Add an off-site copy (next
section), or copy `/srv/familytree/backups` to another disk or machine yourself after the nightly run (for example
`rsync -aH --numeric-ids` as root, which keeps the hard links and owners).

### The off-site copy (S3)

The job copies to an S3 bucket with a key that may do nothing else. Any S3 region works; what follows uses the
AWS command-line tool with an administrator's session of your AWS account, on any machine (the site's machine
needs only the limited key at the end). `my-family-backup` and `eu-central-1` stand for your bucket's name and
region.

1. **A private bucket with versioning.** Versioning keeps earlier copies when the job overwrites or deletes an
   object; the lifecycle rule removes those older versions after 90 days and unfinished uploads after 7. New
   buckets already block public access and encrypt with SSE-S3 by default; the commands make that explicit.

   ```
   aws s3api create-bucket --bucket my-family-backup --region eu-central-1 \
     --create-bucket-configuration LocationConstraint=eu-central-1     # leave this line out in us-east-1
   aws s3api put-public-access-block --bucket my-family-backup --public-access-block-configuration \
     BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
   aws s3api put-bucket-versioning --bucket my-family-backup --versioning-configuration Status=Enabled
   aws s3api put-bucket-lifecycle-configuration --bucket my-family-backup --lifecycle-configuration \
     '{"Rules":[{"ID":"old-versions","Status":"Enabled","Filter":{},"NoncurrentVersionExpiration":{"NoncurrentDays":90},"AbortIncompleteMultipartUpload":{"DaysAfterInitiation":7}}]}'
   aws s3api put-bucket-policy --bucket my-family-backup --policy \
     '{"Version":"2012-10-17","Statement":[{"Sid":"TLSOnly","Effect":"Deny","Principal":"*","Action":"s3:*","Resource":["arn:aws:s3:::my-family-backup","arn:aws:s3:::my-family-backup/*"],"Condition":{"Bool":{"aws:SecureTransport":"false"}}}]}'
   ```

2. **A user limited to that bucket.** `deploy/backup/s3-user-policy.json` allows listing the bucket and getting,
   putting and deleting objects in it, nothing else: the key cannot delete an earlier version, change the bucket's
   settings or see another bucket. So whoever gets hold of the key (or of the machine) can add delete marks but
   cannot destroy the copies: for 90 days every earlier version is still there.

   ```
   sed 's/BUCKET/my-family-backup/g' deploy/backup/s3-user-policy.json > /tmp/backup-policy.json
   aws iam create-user --user-name family-tree-backup
   aws iam put-user-policy --user-name family-tree-backup --policy-name s3-backup-only \
     --policy-document file:///tmp/backup-policy.json
   aws iam create-access-key --user-name family-tree-backup     # prints the key id and the secret, once
   ```

3. **On the site's machine:** install the `aws` command-line tool, then write the bucket, the region and the key
   into `/etc/familytree/backup.env` (root `0600`) and run the job once:

   ```
   sudo install -m 0600 -o root -g root deploy/backup.env.example /etc/familytree/backup.env
   sudo editor /etc/familytree/backup.env
   sudo deploy/backup/install-backup.sh run          # must end with "done (off-site: ok)"
   ```

The job uses only that key: it never reads `~/.aws` or any other credentials. In the bucket it keeps `bundles/`
(the same 14 as on the machine), `photos/media/` and `photos/trash/` (never deleted by the job) and `image/` (the
two newest images). An off-site copy that fails is shown to the administrators but does not turn `/healthz` red;
the local backup counts.

Look at it, as the job does:

```
sudo bash -c 'set -a; . /etc/familytree/backup.env; set +a; AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null \
  aws s3 ls "s3://$FT_BACKUP_S3_BUCKET/bundles/" --region "$FT_BACKUP_S3_REGION"'
```

Check a bundle straight from S3 (no file is written): replace `ls …/bundles/` above by
`s3 cp "s3://$FT_BACKUP_S3_BUCKET/bundles/<name>.tar.gz" - | docker exec -i familytree /familytree backup --verify`.

**A new key** (once a year, or at once if the machine may have been read): create a second access key for the user
with an administrator's session, put the two values in `/etc/familytree/backup.env`, run
`sudo deploy/backup/install-backup.sh run` (it must end with `off-site: ok`), then delete the old key. Older
versions of an object, and objects deleted by mistake, are brought back in the S3 console ("Show versions") or
with `aws s3api list-object-versions` and an administrator's session.

### The application's part

The rest of this chapter is what the application gives the nightly job: one command to take a bundle, one to
check it, one to record the outcome, and one to check a restored folder. All four are subcommands of
`/familytree` in the image.

### Taking a bundle

```
sudo docker exec familytree /familytree backup > /srv/familytree/backups/.tmp-bundle.tar.gz \
  && sudo mv /srv/familytree/backups/.tmp-bundle.tar.gz /srv/familytree/backups/$(date -u +%Y%m%dT%H%M%SZ).tar.gz
```

- No `-t`: with a terminal the command refuses to write a binary stream to it (exit 2). (`docker compose exec`
  needs `-T` for the same reason.)
- The command asks the **running** server over the control socket (as the `admin` commands do), so the server
  stays the only one that touches the data folder. A stopped server cannot be backed up this way; then the data
  folder itself, with the container stopped, is the backup.
- What is in it (a gzip-compressed tar): `tree.ged`, `state/`, `journal/`, `snapshots/`, `logs/audit*` and, as the
  last entry, `MANIFEST.json`. **Not `media/` and `trash/`**: photos never change once stored and are named by the
  SHA-256 of their content, so the host copies them beside the bundles (`rsync`/`aws s3 sync` copy each photo
  once). **Copy `media/`, then `trash/`, then `media/` once more, after the bundle**: a photo moves between the two
  (removed from the last person who had it, brought back by an undo) by a rename at any moment, and in this order a
  move while the host copies does not make it miss the photo. `trash/` holds the photos that only the bundled
  snapshots still need (restoring an older snapshot brings them back). Not `cache/` (thumbnails are made again) or
  `imports/`.
- **One moment.** The server holds the tree and the accounts for the few milliseconds it takes to open every file
  of the bundle, then streams them while everybody carries on. Tree, journal, snapshots, accounts, sessions and
  audit log in one bundle all belong to the same moment: the journal's last entry ends at the bundle's `tree.ged`,
  and the audit log is not behind the account data. A tree that is read-only ("needs admin") is backed up all the
  same; the manifest and the command's message say so.
- **The manifest** gives the format (`familytree-backup/1`), the application's version, the time (UTC), the
  tree's revision and state, the SHA-256 of its canonical dump (independent of xref numbers; two instances
  with the same family have the same one), counts, the size and SHA-256 of every file, every photo the tree
  refers to with its size (`media`), the photos the tree refers to that were not there to begin with
  (`mediaMissing`, e.g. named by an imported GEDCOM file that did not bring them), and the photos only the bundled
  snapshots mention, with their sizes (`snapshotMedia`: removed since, waiting in `trash/`).
- **Deterministic:** fixed order, every entry owned by 65532 with mode 0600 (folders 0700) and the bundle's time,
  no name or time in the gzip header. The same data at the same second gives the same bytes (the very first bundle
  too: it notes in `state/backup.json` that backups have started before it takes the files).
- **Exit status 0 only for a complete bundle that passed its own check.** The command checks the stream against
  its manifest as it passes through. If anything fails (the server cannot be reached, it fails while writing, the
  output cannot be written) the exit status is 1, the message says `FAILED`, and what was written is incomplete:
  the script must not keep it. That is why the example writes to a temporary name and renames only on success.
- Only one bundle at a time; a second request meanwhile gets `another backup is being taken right now` (exit 1).
- The server log gets one line per bundle: `backup: bundle written rev=… state=… files=… bytes=… media=…`.

### Checking a bundle

```
sudo docker run --rm -i --network none --read-only familytree:current backup --verify < bundle.tar.gz
```

Needs no running server (any `familytree` image will do). Exit 0 and one `ok: …` line when every file is
there with its size and SHA-256, nothing else is in it, the tree in it is the one the manifest describes and the
archive is complete; exit 1 and `FAILED: …` with the reasons otherwise (a flipped byte, a missing or extra file, a
bundle cut short — its manifest is last, so a truncated bundle never passes).

### Recording the outcome

The host script ends with one of:

```
sudo docker exec familytree /familytree backup --record ok     --offsite ok   --detail "14 bundles kept, 1203 photos, last bundle 734003 bytes"
sudo docker exec familytree /familytree backup --record failed --offsite none --detail "failed at: bundle check"
```

`--record` is `ok` (the local bundle was taken and kept) or `failed`. `ok` is refused (exit 1, `FAILED: not
recorded: this server has written no bundle in the last 48 hours`, nothing recorded) unless this server has
written a bundle within the last 48 hours since its start: a script that records `ok` whatever happened cannot keep
the site healthy without backups. `--offsite` is `ok`, `failed` or `none`
(no off-site copy set up yet; the default). `--detail` is read, never kept, shown or logged as it is: the server
takes from it only what the host script writes, the counts of a good run (`N bundles kept, N photos, last bundle N
bytes` → `bundles`, `photos`, `bundleBytes`) and the step a failed run stopped at (`failed at: STEP`, STEP one of
the script's steps: start, free disk space, bundle, bundle check, photos, pruning, image, off-site copy, record →
the codes `start`, `disk-space`, `bundle`, `bundle-check`, `photos`, `pruning`, `image`, `offsite`, `record`;
anything else `unknown`). Anything else in the text (a path, the bucket's name, a key, the output of `aws` or
`docker`) is dropped, so none of it can reach the admin page; the details of a failed run are in
`journalctl -u familytree-backup.service`. The record is `state/backup.json`; `backup --status` prints it as JSON. The admin area shows the same (the time of the last good run, the last run with its step or
counts, an off-site copy that failed). A change to the script's wording must be made in `internal/backup` too
(`hostStages`, `okDetail`), or the admin page shows `unknown` and no counts.

### When `/healthz` turns 503 because of the backup

`/healthz` answers 503, and the admin area shows a warning, when the backups are **overdue**. The rule:

1. The 48 hours count from the last successful run (`--record ok`).
2. Before the first successful run, they count from the moment backups became due on this data folder: the first
   start of the server with a tree in it, the first bundle asked for or the first outcome recorded, whichever came
   first.
3. Before any of those (a new site without a tree), backups are not overdue.

So a freshly deployed site is healthy until it has a tree; a site whose timer was never set up, or whose script
dies before it reaches the server, turns unhealthy 48 hours after the server first started with a tree; a site whose
timer stopped, or whose script fails every night, turns unhealthy 48 hours after its last good run. Exactly 48 hours is still healthy. An off-site copy
that fails does not make `/healthz` 503 (it is shown to the administrators). A `state/backup.json` that cannot be
read counts as "backups started at this start", so a lost record cannot hide a broken timer; the next `--record`
replaces it.

The log says it: `health check failing check=backup err="backup: overdue: the last successful backup, 49h0m0s
ago (more than 48h0m0s)"`. Fix the timer or the script, run it once by hand, and `/healthz` is 200 again as soon
as `--record ok` arrives.

After a move to another host the record comes along in the bundle (`state/backup.json`): set the timer up on the
new host within 48 hours of the last good run on the old one.

### Checking a restored folder

The restore rehearsal (and every real restore) unpacks a bundle into an empty folder owned by the server's user,
copies `media/` and `trash/` in beside it, and checks the result before a server is started on it:

```
sudo install -d -o 65532 -g 65532 -m 0700 /srv/familytree/restore-test
sudo tar -xzf bundle.tar.gz -C /srv/familytree/restore-test --same-owner
sudo cp -a /srv/familytree/data/media /srv/familytree/restore-test/      # or: aws s3 sync … media/
sudo cp -a /srv/familytree/data/trash /srv/familytree/restore-test/      # or: aws s3 sync … trash/
sudo docker run --rm --network none --read-only -v /srv/familytree/restore-test:/restore:ro \
  familytree:current restore-check /restore
```

It needs no running server and changes nothing. It checks `MANIFEST.json`; every file it lists (size, SHA-256)
and no other file in `tree.ged`, `state/`, `journal/`, `snapshots/`, `logs/audit*`; every photo in the manifest
(`media` and `snapshotMedia`) is in `media/` or `trash/` with its size and with the content its name promises (the
server moves a photo the tree has back from `trash/` at its start); `tree.ged` reads strictly, validates, is GEDCOM
5.5/5.5.1 and every person has a `_UID` of their own (what the server needs to start writable); the tree has the
manifest's canonical hash, people and families; and the journal's last entry ends at this `tree.ged` at the
manifest's revision.

Standard output is **one line, the SHA-256 of the tree's canonical dump**; everything else goes to standard error.
Two instances hold the same family when the lines are equal: compare the line of the restored folder with the
`canonicalSha256` in the manifest, or with the line of another restore. Exit status 0 when everything passed, 1
with the list of problems otherwise (a bundle taken while the tree needed an administrator fails here too, and
says so in a note), 2 when the command line was not understood.

`MANIFEST.json` may stay in the restored data folder: the server ignores it.

### Exit statuses and messages

| Status / message | Meaning |
|---|---|
| 0 | Done. |
| 1, `FAILED: …` | Not done; for `backup`, what was written must be thrown away. The message, and for `backup` the server log, say why. |
| 2 | The command line was not understood, or `backup` was asked to write to a terminal (leave out `-t`; with `docker compose exec`, add `-T`). |
| `the server is not running here` | As for the `admin` commands: the container is not up, or the command ran on the host. |
| `another backup is being taken right now` | Two runs overlapped. Try again when the first has finished. |
| `the server could not write the record` | The disk or the quota is full. The record is in effect in the server's memory (health uses it) but is lost at a restart. |
| `not recorded: this server has written no bundle in the last 48 hours` | `--record ok` without a bundle taken from this server (since its start) in the last 48 hours. The script recorded success for a run that took no bundle: fix the script, take a bundle, record again. |

## Restoring onto a new machine

A backup bundle plus the photo copies beside it is the whole site: the tree, its history and snapshots, the
accounts and their signed-in devices, the audit log and the record of the backups. This is the way back after
losing the machine or its disk, and also after a data folder that is damaged beyond the ways out of
["needs admin"](#the-site-is-read-only-needs-admin). It needs the backups folder (`/srv/familytree/backups`, from
another disk or machine) or the off-site copy in S3.

1. **The machine.** Install the requirements (README) and clone the repository. Use the version that wrote the
   backup or a newer one: an older version refuses account data written by a newer one.
2. **The host files**, as for a new installation but without starting the container: with nginx, `dirs` (the
   site's names and time zone) and `secret`; standalone, the commands under
   [A machine with nothing on ports 80 and 443](#a-machine-with-nothing-on-ports-80-and-443) up to `config -q`.
   A new proxy secret is fine. The data folder `/srv/familytree/data` must be **empty**.
3. **The backups, from S3** (skip this when the backups folder came along). Put the off-site key into
   `/etc/familytree/backup.env` as in [The off-site copy](#the-off-site-copy-s3), install the `aws` tool, and fetch
   the bucket into the backups folder; its layout is the same:

   ```
   sudo bash -c 'set -a; . /etc/familytree/backup.env; set +a; AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null \
     aws s3 sync "s3://$FT_BACKUP_S3_BUCKET/" /srv/familytree/backups/ --region "$FT_BACKUP_S3_REGION"'
   ```

4. **The image.** Either build it (`make builder && make image`) or load the one the backup saved, which needs no
   build and no registry:

   ```
   sudo gunzip -c /srv/familytree/backups/image/familytree-<id>.tar.gz | sudo docker load   # "Loaded image: familytree:current"
   ```

5. **Unpack the newest bundle and put the photos beside it**, owned by the server's user:

   ```
   sudo ls /srv/familytree/backups/bundles/                     # the names are the time (UTC); take the newest
   sudo tar -xzf /srv/familytree/backups/bundles/<name>.tar.gz -C /srv/familytree/data --same-owner
   sudo rsync -a /srv/familytree/backups/photos/media/ /srv/familytree/data/media/
   sudo mkdir -p /srv/familytree/backups/photos/trash            # an empty trash is not in the S3 copy
   sudo rsync -a /srv/familytree/backups/photos/trash/ /srv/familytree/data/trash/
   sudo chown -R 65532:65532 /srv/familytree/data
   sudo chmod -R u=rwX,go= /srv/familytree/data
   ```

   Photos that no person has any more (copies kept for older bundles) may come along; the server moves them to the
   trash after a day.
6. **Check it before the server starts on it.** The line printed must equal the bundle's `canonicalSha256`:

   ```
   sudo docker run --rm --network none --read-only -v /srv/familytree/data:/restore:ro familytree:current restore-check /restore
   sudo tar -xzOf /srv/familytree/backups/bundles/<name>.tar.gz MANIFEST.json | jq -r .tree.canonicalSha256
   ```

   Exit status 1 lists what is wrong (see [Checking a restored folder](#checking-a-restored-folder)). Fix it
   first: an older bundle, or photos from the other copy. When the only problems left are photos that are in
   neither copy, those photos are lost; the site can start without them (the people keep the reference, the
   picture is not shown).
7. **Start**, check, and finish the front end:

   ```
   sudo docker compose config -q && sudo docker compose up -d
   sudo docker logs familytree 2>&1 | grep 'tree opened'                  # state=ready
   ```

   Point the DNS records at the machine, then (with nginx) `nginx-http`, `cert` and `nginx-https`; Caddy gets its
   certificate by itself. Under the same names, everybody's devices are still signed in and their links still work.
8. **The backup job:** `sudo deploy/backup/install-backup.sh install` and `run`, within 48 hours of the last good
   run on the old machine (the record came along in the bundle; after that `/healthz` turns 503).

Changes made after the bundle was taken are lost; the journal ends at the bundle's tree. To restore onto the same
machine, stop the container (`sudo docker stop familytree`), move the damaged folder aside
(`sudo mv /srv/familytree/data /srv/familytree/data.damaged-$(date -u +%Y%m%dT%H%M%SZ)`), create an empty one
(`sudo install -d -m 0700 -o 65532 -g 65532 /srv/familytree/data`) and go on from step 5.

## Moving to another machine

From a running site there is a simpler way than a restore: copy the whole folder while the server is stopped.

1. Prepare the new machine: requirements, repository, image (`make image`, or `docker load` of
   `/srv/familytree/backups/image/…` from the old one), and the host files of step 2 above with the same names.
   Copy `/etc/familytree/backup.env` too if there is one.
2. On the old machine: `sudo deploy/backup/install-backup.sh remove`, then stop the site
   (`sudo docker compose stop`: here a stopped site is what you want).
3. Copy `/srv/familytree` to the new machine as root, keeping owners, modes and hard links, for example
   `sudo rsync -aH --numeric-ids /srv/familytree/ root@<new machine>:/srv/familytree/` (or `tar` with
   `--numeric-owner`). The data folder of a stopped server is consistent by itself.
4. On the new machine: steps 7 and 8 of the restore (start, DNS, front end, backup job).
5. When the new site works: [uninstall](#uninstalling) the old one.

The site is down from step 2 until the DNS change has reached the family's devices. Keep the old machine's data
until the new site has run a nightly backup.

## Upgrading

```
sudo deploy/backup/install-backup.sh run        # a fresh backup first
git pull
make image                                      # the site keeps running meanwhile
sudo docker compose config -q && sudo docker compose up -d
sudo docker compose ps                          # healthy again
sudo docker logs familytree 2>&1 | grep -E 'familytree starting|tree opened'
```

- `make image` builds `familytree:<commit>` and moves `familytree:current` only when every test gate passed (see
  the README, "Upgrading", for what to do when a new vulnerability advisory stops the build). `up -d` then replaces
  the container; the data folder is read by the new version as it is. Never `docker compose stop` before `up`.
- If the release changed files under `deploy/`: with nginx, `sudo deploy/install.sh status` names the installed
  files that differ from the repository, and `sudo deploy/install.sh nginx-https` installs them (with its usual
  test and rollback); `sudo deploy/backup/install-backup.sh install` refreshes the backup job. Standalone, `up -d`
  also starts a newly pinned Caddy image; `make caddy-check` validates a changed Caddyfile first.
- **Going back** to the previous image: `sudo docker tag familytree:<previous commit> familytree:current`, then the
  same `config -q && up -d` (`docker image ls familytree` lists the images built so far, and the backup keeps the
  two newest running images). If the newer version has already written something the older one cannot read, the
  older one says so at start (for example "the server could not read its account data": *written by a newer
  version*); then restore the bundle taken before the upgrade, or stay on the newer version.

## Uninstalling

Everything the installation added, in an order that never leaves nginx with a configuration it cannot load.
First keep what you may want later: an export from the admin area (the ZIP holds the tree and its photos), and
the newest bundle with `backups/photos/` if the history and accounts matter.

1. The backup job: `sudo deploy/backup/install-backup.sh remove` (and `sudo systemctl revert
   familytree-backup.service` beforehand if you added a drop-in).
2. **With nginx:** take the site out of nginx first. `disable` removes only the `sites-enabled` link, tests and
   reloads; it works even while `nginx -t` fails because of this site:

   ```
   sudo deploy/install.sh disable
   sudo rm /etc/nginx/sites-available/familytree /etc/nginx/snippets/familytree-*.conf /etc/nginx/conf.d/30-familytree.conf
   sudo nginx -t && sudo systemctl reload nginx
   ```

   Only then the files that nginx no longer reads, and the certificate:

   ```
   sudo docker compose down
   sudo rm -r /etc/familytree /var/log/nginx/familytree
   sudo certbot delete --cert-name familytree
   ```

   The ACME webroot (`/var/www/letsencrypt` by default) may be used by other sites: leave it.
3. **Standalone:** `sudo docker compose -f compose.standalone.yaml down -v` (`-v` also deletes Caddy's volumes
   with the certificates), then `sudo rm -r /etc/familytree`.
4. The data and the backups, **gone for good**: `sudo rm -r /srv/familytree`.
5. The images and the build cache: `docker image ls familytree` and `docker image rm` each one listed
   (standalone: also the `caddy` image), and `docker buildx rm familytree`, which removes the project's builder
   with its whole cache and nothing else.
6. An S3 bucket and its user, if you made them, are deleted in your AWS account.

## Watching the site

`/healthz` is the one address to watch. It answers `200` with the body `ok` when all is well, and `503` with the
body `unavailable` (never more than that) when one of these fails:

| Check (in the server log) | Fails when |
|---|---|
| `store` | the disk is under the free-space floor, or the data folder cannot be written |
| `tree` | the tree is not open |
| `auth` | the account data could not be read at start, or a change to it is held in memory only |
| `backup` | the last successful backup is more than 48 hours old |

The response does not say which one; the server log does (`health check failing check=...`), and administrators
see the same as a warning in the admin area. Docker shows it as the container's health
(`sudo docker ps`: `healthy` / `unhealthy`).

- **From outside.** Point any uptime monitor at `https://<your name>/healthz` (expect status 200), with its
  certificate-expiry warning switched on. That covers the machine, the proxy, the certificate, the disk and the
  backups in one check. The address needs no sign-in and tells a stranger nothing.
- **On the machine.** `sudo deploy/install.sh status` (with nginx) and `sudo deploy/backup/install-backup.sh status`
  show the installed files, the timer and the last backup run; `systemctl list-timers familytree-backup.timer`
  shows when the next run is due.

## Troubleshooting

For a container that will not start, see [The first start](#the-first-start); for `/healthz` turning 503
over backups, see [When `/healthz` turns 503 because of the backup](#when-healthz-turns-503-because-of-the-backup).

### Lost admin access

All of these are run on the machine that runs the site and take effect at once; the server is not restarted. Every one of them is
written to the audit log (`logs/audit.jsonl` in the data folder, actor `cli`).

Two rules behind everything in this section:

- **The first admin password of an account is set from a fresh sign-in, within a day.** Only a device that signed in
  with the link issued for the administrator (by `admin invite`, `admin reset-password`, or by another administrator)
  may set the password, and only in the 24 hours after that link was first opened. A device that has been signed in
  to the account for longer is told that it needs a new invitation. So: open the link and set the password in one
  sitting. If the day ran out, run `admin invite` again (or have another administrator issue a new invite) and open
  the new link: on another device, or on the one that is still signed in, where the page offers "Belépés ezzel a
  meghívóval" (Sign in with this invitation). Pressing it there signs that device in afresh with the new link (it
  counts as one of the link's three devices, and the device keeps its place among the account's five), and the
  password screen follows.
- **An account that becomes an administrator, or loses its password, is signed out everywhere** and gets a fresh
  link. A device that was signed in to it before does not come along.

#### An administrator has no signed-in device left

(New phone, cleared browser, the 180 days without a visit ran out, or the link was never opened in time.)

```
sudo docker exec familytree /familytree admin invite
```

With one administrator that is all. With several the command lists them and asks which one:

```
familytree admin invite: there are several administrators. Say which one with --account ID:

ACCOUNT      NAME         ROLE   STATE    ADMIN PASSWORD  DEVICES  LAST SEEN
a829fb78160  Kovács Géza  admin  enabled  set             0        2026-12-13 09:00 UTC
a9c0a3c0430  Nagy Réka    admin  enabled  set             2        2027-02-01 18:20 UTC

sudo docker exec familytree /familytree admin invite --account a829fb78160
```

The new link replaces any earlier link of that account. Devices of the account that are still signed in stay
signed in, the admin password stays what it was, and the wait after wrong passwords is cleared. An old or new link
opened on such a device just opens the site and uses nothing up, with one exception: for an administrator who has
no admin password yet, the new link opened on a device that came in with another link signs that device in afresh,
so that it may set the password (see the rule above).

If another administrator can still sign in, they can do the same without a shell: a new invite for the account
(the account's "Új meghívó" / "New invite" in the admin area; `POST /api/admin/accounts/{id}/invite` in
`docs/API.md`).

#### A relative's link has run out, and nobody can get into the admin area

An administrator normally makes a relative a new link in the admin area ("Új meghívó"). When no administrator can
get in right now, the command line can make one, for an account that is not an administrator:

```
sudo docker exec familytree /familytree admin list --all
sudo docker exec familytree /familytree admin family-link --account a51c2e07d19
```

It prints:

```
A fresh sign-in link for:

  a51c2e07d19  Kovács Mária  (editor)

Earlier links of this account no longer work. Devices that are signed in stay signed in.

The line that starts with https:// is the sign-in link. Send it to this person alone.
It works until 2027-06-14 11:10 UTC, on several devices, however often it is opened;
it ends when a new link is made for this account or an administrator ends it in the admin area.
Whoever has the link can sign in as this person, with this person's rights: pass it on privately.

https://csaladfa.example.org/join#…
```

As with `admin invite`, the link is the only line on standard output.

**What a family link is.** Every link of an editor or a viewer, whether the admin area or this command made it,
works from the moment it is made until **180 days** later, however often it is opened and on how many devices one
after another (a phone, a computer, the browser inside WhatsApp or Messenger, which may keep no cookie, so that
every opening is a new device). The account still has at most five signed-in devices. When a sixth comes in with
the link, the first of these that exists gives way:

1. a device that came in with the same link in the same kind of browser (almost certainly the same browser, which
   forgot it was signed in);
2. when the person comes in on another kind of device after opening the link several times in such a browser, the
   oldest of those leftovers (one device of each kind always stays);
3. a device unused for 24 hours;
4. a device that came in with the same link and was unused for at least 10 minutes (the server notes a device's use
   to within 10 minutes, so it waits until the device looks unused for 20; a device in use is never pushed out this
   way).

Otherwise the page says "Már öt eszközön be van lépve" and an administrator signs a device out. Every new device is a notice
for the administrators, naming the device that gave way; after three unread notices about the same link, further
sign-ins with it are counted in the newest of them ("összesen 12 belépés történt") instead of each adding one, so a
link opened again and again cannot push other notices (a wrong admin password, say) off the list. The audit log
still records every sign-in. On the account's page an open family link shows how many sign-ins it gave, not how
many devices: every opening in a browser without cookies counts. An administrator's link follows a stricter rule:
30 days to its first use, then three devices within 24 hours. Which rule applies goes by the account's role when
the link is used, not when it was made.

**What it risks.** Whoever has the message can sign in as that person, with that person's rights (an editor can
change the tree), for 180 days, on as many devices as they like. Send it to that person alone, privately, and not
where it could be forwarded or logged.

**How it ends.** A new link for the account ends the old one (the old one then shows the personal "this invitation
has expired" page). An administrator ends it at once in the admin area ("Meghívó megszüntetése"), or by signing
out from the account's page a device that came in with it, or by disabling the account; the link then answers like
one that never existed. An account that becomes an administrator, or stops being one, loses its links too.
`admin family-link` refuses an administrator (use `admin invite`), and names the accounts that can have a family
link when the id is unknown or the account is disabled.

#### An administrator forgot the admin password

If a second administrator is at hand, they clear it ("Remove the admin password" on the account's page in the admin
area; `POST /api/admin/accounts/{id}/password/clear`). That signs the account out on all its devices and gives the second
administrator a fresh link to pass on; the one who forgot opens it and sets a new password, within a day of opening
it.

Otherwise:

```
sudo docker exec familytree /familytree admin list
sudo docker exec familytree /familytree admin reset-password --account a829fb78160
```

This removes the password, **signs the account out on all its devices**, ends its earlier links and prints a fresh
link. The administrator opens the link and is asked to set a new password (within a day of opening it; after that
it takes another `admin invite`). The sign-out is deliberate: after a reset the only way in, and the only device
that may set the new password, is the one that opens the link you are holding. Other accounts are not touched.

#### A device of the only administrator is lost or stolen

Do **not** reset the password: without the password that device has no more than an editor's rights.

1. `admin invite` → the administrator signs in on a device they trust.
2. They enter the admin password, open their own account in the admin area and sign the lost device out. If the
   link that device signed in with was still good (less than a day old), it is ended with it.

Somebody guessing the admin password on the lost device cannot lock the administrator out: the wait after a wrong
password belongs to the device it was entered on, and the administrators get a notice after three wrong attempts
in a row that names the device.

If the password may be known to whoever has the device, use `admin reset-password` instead: it signs every device
of the account out, the lost one included.

#### There are accounts, but none of them is an administrator who can sign in

The application never lets the last administrator who can do admin work be demoted or disabled. Another
administrator counts only if somebody can open their admin window: with an admin password, a signed-in device or a
working link is enough; without one, it takes a working new link or a device that may still set the password (one
that came in with the newest link, within the day after it was first opened). An account that nobody ever opened,
one that is signed out everywhere with no working link, and one that is signed in but has no password and no device
or link left that may set it, do not count as "another administrator". So this only happens after `state/auth.json` was damaged or edited by hand. `admin invite` then answers with the list of all accounts, and
with `--account` it enables that account, makes it an administrator and prints its link:

```
sudo docker exec familytree /familytree admin list --all
sudo docker exec familytree /familytree admin invite --account a9c0a3c0430
```

This promotion works only while there is no usable administrator; otherwise `--account` must name one.

### "the server could not read its account data"

The log of the last start says which file and why (`sudo docker logs familytree 2>&1 | grep auth:`).

- *Written by a newer version*: an older image was started on the data of a newer one. Start the newer image.
- *Cannot be read* (permissions, I/O error): fix the file's owner (`65532:65532`, mode `0600`) or the disk, then
  `sudo docker restart familytree`.

While this lasts nobody can sign in and nothing about accounts can be changed; the file is left exactly as it is.
The server says so everywhere instead of passing for a new site: `/healthz` answers `503` (the log line
`health check failing` names `check=auth`), so the container shows as unhealthy and a rollout or rollback that
checks health stops there; the page gets `503` instead of "this site is not set up yet"; and every admin command,
`admin list` included, answers with the message above instead of "there are no accounts yet".

A `state/auth.json` that can be read but is not valid JSON is handled by the server itself: it is moved to
`state/damaged-<time>-auth.json`, the log says so, and the site starts without accounts. Get it back from the
last backup if there is one (stop the container, put the file in place, start); otherwise go on below.

### Starting the accounts afresh (last resort)

When the account data is lost for good. The tree, the photos and the history are not affected; every relative
needs a new invite, and the links between accounts and people in the tree have to be set again.

```
sudo docker stop familytree
sudo mv /srv/familytree/data/state/auth.json /srv/familytree/auth.json.old-$(date -u +%Y%m%dT%H%M%SZ)
sudo docker start familytree
sudo docker exec familytree /familytree admin invite --name "Kovács Géza"
```

### `/healthz` is 503 and the log says `check=auth`

Either the account data could not be read at start (see above), or something about the accounts is in effect in
the server's memory that is not on disk yet: a sign-out or a disabling that an administrator did while the disk was
full (the page told them "done, but not saved yet"), or audit entries that could not be written. The log has
`accounts: changes are in effect that are not on disk yet`.

**Do not restart the server in that state**: a restart would bring the signed-out device or the disabled account
back and lose the waiting audit entries. Free space on the disk; the server tries again every 20 seconds, logs
`accounts: everything is on disk again`, and `/healthz` returns to `200` by itself.

If the server did stop in between (a crash, a power cut), the next start notices that accounts were changed
without a record: the log has `accounts were changed without a trace in the audit log`, the audit log gets an
`audit-gap` entry with the numbers of the missing entries, and the administrators get a notice. Look over the
accounts and their devices in the admin area; nothing else is needed.

### When a command does not work

| Message | Meaning |
|---|---|
| `the server is not running here: nothing answers on its control socket` | The container is not up (`sudo docker ps --filter name=familytree`), or the command was run on the host instead of with `docker exec`. If the server log of the last start has `the control channel could not be opened`, the line says why; fix it and restart the container. |
| `this user may not use the server's control socket` | The command was run as another user (`-u`/`--user`). Run it without that option: it must run as the server's own user, 65532. Root is refused too, because the container has no capabilities. |
| `the server could not write the change` | The data folder is at its quota or the disk is under the free-space floor (`/healthz` is 503 then). Free space on the disk; nothing was changed. |

### The site is read-only: "needs admin"

**What it is.** At start the server checks `tree.ged`. If the file cannot be read the way this application writes
it, or fails validation (somebody is their own ancestor, a link points nowhere), or was put there by another
program (another GEDCOM version, people without `_UID`), the server does not crash and does not guess: it shows
what a tolerant reader makes of the file and refuses every change.

**How it shows.**

- The log of the start has one `level=ERROR` line beginning `the tree is READ-ONLY and needs an administrator`, with
  `reason=…`, the number of problems and their codes (never names).
- `GET /api/me` says `"tree": {"state": "needs-admin", …}`; every change answers `503 needs-admin`; the page shows
  the tree with a notice.
- `/healthz` stays `200`: the site is up and readable. (A *full disk* is something else: then `/healthz` is 503 and
  changes answer `507`; free space and it recovers by itself. So is account data that could not be read: see
  "the server could not read its account data".)
- Nothing is deleted while this lasts: the housekeeping moves no photo to the trash and purges nothing. Snapshots
  are still taken, **of the file as it is** — so the newest snapshot may already be a copy of the damaged file.

**How it happens.** Almost always: `tree.ged` was edited or replaced by hand, or with another genealogy program,
directly in the data folder. Do not do that; the way to bring in a file from another program is the import in the
admin area (it checks, repairs and keeps a snapshot first). Rarely: a damaged disk.

**The way out: the admin area.** An administrator (with the admin password entered) sees the reason on the admin
page (`GET /api/admin/status`: `alerts` has `needs-admin`, `tree.loadProblem` says why: `not-canonical`,
`gedcom-version`, `uids`, `unreadable`, and `tree.problems` lists the problems by code and record id). Three ways out,
each of which keeps a forced snapshot of the file as it is first, so each can itself be taken back:

1. **Repair** (`POST /api/admin/repair`): fixes what needs no guessing (canonical form, missing `_UID`s, one-sided
   family links) and keeps every person. When the tree still would not be valid (a loop of ancestors, …) it answers
   `repair-failed` with the problems and writes nothing; then use 2 or 3.
2. **Restore a snapshot** (`POST /api/admin/snapshots/restore`): the newest one from before the trouble began.
3. **Import** a good file (`POST /api/admin/import`, then confirm), e.g. an export or a file from another program.

The server need not be stopped for any of these, and open pages notice the new revision by themselves.

**When the admin area cannot be used** (no administrator can sign in), the same is done by hand, with the server
stopped:

```
# 1. Why, and since when? Note the time of the first READ-ONLY line.
sudo docker logs familytree 2>&1 | grep -E 'READ-ONLY|tree opened'

# 2. Stop the server. Never change files in the data folder while it runs.
sudo docker stop familytree

# 3. Keep the file as it is now, outside the data folder.
sudo cp -p /srv/familytree/data/tree.ged /srv/familytree/tree.ged.needs-admin-$(date -u +%Y%m%dT%H%M%SZ)

# 4. Choose the newest snapshot from BEFORE the trouble began. The name is the time (UTC) it was taken:
#    20261213T013000.000Z-daily.ged.gz, …-forced-import.ged.gz (taken just before an import), and so on.
sudo ls -l /srv/familytree/data/snapshots/
sudo sh -c 'zcat /srv/familytree/data/snapshots/20261213T013000.000Z-daily.ged.gz | head -n 20'   # a look inside

# 5. Put it in place, owned by the server's user.
sudo sh -c 'zcat /srv/familytree/data/snapshots/20261213T013000.000Z-daily.ged.gz > /srv/familytree/data/tree.ged'
sudo chown 65532:65532 /srv/familytree/data/tree.ged
sudo chmod 600 /srv/familytree/data/tree.ged

# 6. Start and check: the line must say state=ready (or state=empty for a tree nobody is in yet).
sudo docker start familytree
sudo docker logs --since 2m familytree 2>&1 | grep -E 'READ-ONLY|tree opened'
```

What this means for the family: changes made after that snapshot was taken are not in the tree any more (they are
still listed in `journal/`, for reading). "Undo" does not reach back across the replacement. Accounts and
sessions are untouched.

**After step 6 everybody who has the site open must load it again** (close and reopen the page, or reload). A page
that was open while the file was replaced still holds the tree as it was before, and the server refuses its changes
(`409 stale-revision`: "the tree has changed, look at it again") until it has fetched the new one. Whenever the
server finds at start that `tree.ged` is not what its journal last recorded (a file put back by hand, a journal
whose last lines were lost in a crash), it writes an "outside change" marker to the journal and moves the tree's
revision number forward to the current time in seconds, far above any number an open page can hold. So the
revision jumps (for example from 42 to 1797163200), and the log says
`the tree file is not what the journal expects; it was changed outside the application`. Photos are untouched by
the replacement itself; a photo that only the lost changes referred to is moved to `trash/` by the housekeeping
after a while, and kept there for at least 30 days.

If the log still says READ-ONLY, the snapshot chosen was itself a copy of the damaged file: repeat from step 2
with an older one. If no snapshot is good, restore `tree.ged` from the backup the same way. Deleting `tree.ged`
is not a way out: the site would start as an empty tree.

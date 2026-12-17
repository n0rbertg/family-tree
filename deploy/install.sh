#!/usr/bin/env bash
# ============================================================================
# Családfa / Family Tree: host-side installer (nginx + certificate + folders).
#
#   sudo FT_HOST=csaladfa.example.org [FT_ALIAS_HOST=family.example.org] \
#        FT_TZ=Europe/Budapest deploy/install.sh dirs
#   sudo deploy/install.sh <stage>
#
# Stages, in the order a new host needs them (each one is safe to repeat):
#
#   dirs         /srv/familytree (+ data/, backups/), /etc/familytree (+ www/ with
#                the "restarting" page, + site.env with the site's names and
#                time zone), the nginx log folder, the ACME webroot
#   secret       the nginx<->app proxy secret (generated once, never printed)
#   nginx-http   conf.d + snippets + the :80 vhost, nginx -t, reload
#   cert         Let's Encrypt certificate for the site's names (dry run first)
#   nginx-https  the full vhost (:80 + the :443 servers), nginx -t, reload
#   status       report of everything above; changes nothing (it writes one
#                probe file into the ACME webroot and removes it again)
#   disable      back out: remove ONLY the sites-enabled/familytree link,
#                nginx -t, reload. Every file stays; nginx-https enables again.
#   render DIR   write the nginx files as they would be installed into the
#                empty folder DIR and stop (no root needed, nothing else touched)
#
# The site's names. FT_HOST is the address of the site. FT_ALIAS_HOST is
# optional: a second name that only forwards (302) to FT_HOST with the same
# path and query plus lang=en, i.e. an English address. Without it there is
# one name, one certificate name and no forwarding server. The `dirs` stage
# writes them to /etc/familytree/site.env (root 0644, no secret), which
# docker compose also reads; every later stage takes them from there, so they
# are given once. To change them: run `dirs` again with the new values, then
# recreate the container, then `nginx-http`, `cert` and `nginx-https`.
#
# Between `secret` and `nginx-https`, build and start the container (in the
# repository root; compose.yaml has no build section, the image comes from
# `make image`, and compose reads /etc/familytree/site.env and the root-only
# /etc/familytree/proxy.env):
#   make image && sudo docker compose up -d
#
# Backing out, and why the order matters: once the :443 vhost is enabled, the
# WHOLE host's `nginx -t` needs /etc/familytree/nginx-proxy-secret.conf and
# the certificate in /etc/letsencrypt/live/familytree. Delete either while the
# link is there and every site's next reload (and the certbot renewal hook)
# fails. So: the link first, the files last.
#   1. sudo deploy/install.sh disable
#   2. only then, by hand and only if wanted: sites-available/familytree,
#      snippets/familytree-*.conf and conf.d/30-familytree.conf in /etc/nginx,
#      then /etc/familytree, then `certbot delete --cert-name familytree`
# If it already happened: `secret` puts a missing nginx-proxy-secret.conf back
# (same secret, from proxy.env); for anything else `disable` works even while
# `nginx -t` fails because of this project's vhost.
#
# Rules this script keeps (the nginx may also serve other sites):
#   * Additive only. It writes a file only if the file does not exist yet or
#     carries the line "familytree-managed"; anything else is refused. It
#     never edits nginx.conf or another site's files.
#   * Every nginx change is: check the other sites and `nginx -t` BEFORE
#     touching anything -> write -> `nginx -t` -> reload -> check the other
#     sites again. If `nginx -t` fails or reports a server name that now
#     conflicts, or another site answers differently after the reload, this
#     script's own change is rolled back.
#   * Secrets are never printed, logged or put on a command line.
#
# Checking the other sites (optional hook). If the same nginx serves other
# sites, put an executable script at deploy/check-other-sites.sh (or name one
# with FT_OTHER_SITES_CHECK) that requests each of them and exits non-zero if
# one answers differently from before. It runs before and after every nginx
# change, and a failure afterwards rolls the change back. Without such a
# script the installer says so in one line and carries on (nginx -t and the
# server-name conflict check still run).
# Once a host has a hook, it must not disappear unnoticed (a copy of the
# repository without it, a checkout that lost the exec bit). So `dirs`, when it
# finds a usable hook, also writes /etc/familytree/other-sites-required; while
# that file exists, every stage that changes nginx refuses to run without a
# usable hook (`disable` warns loudly and goes on, it is the way out; `status`
# reports it). Delete the file by hand only when the host no longer serves
# other sites.
#
# Settings (environment):
#   FT_HOST=<name>                         the site's address; `dirs` needs it
#                                          the first time (then: site.env)
#   FT_ALIAS_HOST=<name>                   optional forwarding (English) name
#   FT_TZ=<zone>                           dirs: time zone for the app, e.g.
#                                          Europe/Budapest (default: the one in
#                                          site.env, else /etc/timezone, else UTC)
#   FT_ACME_WEBROOT=/var/www/letsencrypt   certbot webroot (created if missing)
#   FT_UPSTREAM=127.0.0.1:8787             where the container is published
#   FT_NGINX_DIR=/etc/nginx                Debian/Ubuntu layout expected
#   FT_NGINX_USER=<user>                   default: `user` from nginx.conf
#   FT_NGINX_GROUP=<group>                 default: group from that `user` line,
#                                          else the user's primary group
#   FT_LE_EMAIL=<address>                  only on a host with no certbot account
#   FT_ROTATE=1                            secret: make a new value
#                                          (sudo FT_ROTATE=1 deploy/install.sh secret)
#   FT_FORCE_HTTP=1                        nginx-http: go back from https to http
#   FT_OTHER_SITES_CHECK=<path>            the other-sites hook, if not the default
#   FT_MIN_FREE_GB=4                       refuse to run with less free on /
#
# Moving to another host: copy the repository (deploy/ is enough for this
# script), bring or write the other-sites hook for THAT host if it has other
# sites, then run the stages above in order. Needs bash, coreutils, curl,
# openssl, nginx, certbot.
#
# Testing without root: FT_SANDBOX=<dir> runs every stage against a throw-away
# tree under <dir> (see the sandbox section below). Never used in production.
# ============================================================================
set -Eeuo pipefail
umask 077
export LC_ALL=C

MARKER='familytree-managed'
CERT_NAME='familytree'
APP_UID=65532
APP_GID=65532

SELF_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

say()  { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
warn() { printf 'WARNING: %s\n' "$*" >&2; }
die()  { printf '\nFAILED: %s\n' "$*" >&2; exit 1; }
loud() {
  printf '\n' >&2
  printf '######################################################################\n' >&2
  printf '## %s\n' "$@" >&2
  printf '######################################################################\n' >&2
}

usage() { sed -n '2,/^# =\{20,\}$/p' "${BASH_SOURCE[0]}" | sed -n '2,$p' | sed 's/^# \{0,1\}//'; }

# ---------------------------------------------------------------------------
# Sandbox (unprivileged test mode)
#
# FT_SANDBOX=<dir> prefixes every path with <dir>, maps every owner to the
# current user, moves the listen ports to loopback high ports, tests and
# reloads a private nginx (<dir>/etc/nginx/nginx.conf, pid <dir>/run/nginx.pid)
# and replaces certbot with a self-signed certificate. <dir> must contain the
# file .familytree-sandbox, and the script must NOT be root.
#   FT_SANDBOX_SRC         alternative deploy/ source tree (to test bad input);
#                          its check-other-sites.sh, if any, is the default hook
#                          (without FT_SANDBOX_SRC a sandbox has no default hook,
#                          so the repository's own is never run by a test)
#   FT_SANDBOX_HTTP_PORT   default 18080     FT_SANDBOX_HTTPS_PORT   default 18443
# ---------------------------------------------------------------------------
SB=${FT_SANDBOX:-}
SRC=$SELF_DIR
HTTP_PORT=80
HTTPS_PORT=443
if [[ -n $SB ]]; then
  [[ $SB =~ ^/[A-Za-z0-9._/-]+$ ]] || die "FT_SANDBOX must be a plain absolute path"
  [[ -f $SB/.familytree-sandbox ]] || die "FT_SANDBOX=$SB has no .familytree-sandbox file; not a sandbox"
  (( EUID != 0 )) || die "sandbox mode is for unprivileged tests; do not run it as root"
  SRC=${FT_SANDBOX_SRC:-$SELF_DIR}
  HTTP_PORT=${FT_SANDBOX_HTTP_PORT:-18080}
  HTTPS_PORT=${FT_SANDBOX_HTTPS_PORT:-18443}
  [[ $HTTP_PORT =~ ^[0-9]+$ && $HTTPS_PORT =~ ^[0-9]+$ ]] || die "sandbox ports must be numbers"
fi

# Paths as written in the repo files, and the paths actually used.
D_ETC=/etc/familytree
D_LE=/etc/letsencrypt
D_LOG=/var/log/nginx/familytree
D_WEBROOT=/var/www/letsencrypt
D_UPSTREAM=127.0.0.1:8787

FT_ACME_WEBROOT=${FT_ACME_WEBROOT:-$D_WEBROOT}
FT_UPSTREAM=${FT_UPSTREAM:-$D_UPSTREAM}
FT_NGINX_DIR=${FT_NGINX_DIR:-/etc/nginx}
[[ $FT_ACME_WEBROOT =~ ^/[A-Za-z0-9._/-]+$ ]] || die "FT_ACME_WEBROOT must be a plain absolute path"
[[ $FT_NGINX_DIR =~ ^/[A-Za-z0-9._/-]+$ ]]    || die "FT_NGINX_DIR must be a plain absolute path"
[[ $FT_UPSTREAM =~ ^[A-Za-z0-9.-]+:[0-9]+$ ]] || die "FT_UPSTREAM must look like 127.0.0.1:8787"

ETC_DIR=$SB$D_ETC
SRV_DIR=$SB/srv/familytree
NGINX_DIR=$SB$FT_NGINX_DIR
LE_DIR=$SB$D_LE
LOG_DIR=$SB$D_LOG
WEBROOT=$SB$FT_ACME_WEBROOT
UPSTREAM=$FT_UPSTREAM
RUN_DIR=$SB/run

SECRET_ENV=$ETC_DIR/proxy.env
SECRET_INC=$ETC_DIR/nginx-proxy-secret.conf
SITE_ENV=$ETC_DIR/site.env
OTHERS_REQUIRED=$ETC_DIR/other-sites-required
# Files of the temporary password gate that older versions of this installer
# set up before the site had its own sign-in (stages `gate` / `gate-remove`,
# removed). Nothing includes them any more; nginx-https and disable remove any
# that are left, so a host installed with such a version ends up clean.
LEGACY_GATE=("$ETC_DIR/nginx-gate.conf" "$ETC_DIR/gate.htpasswd" "$ETC_DIR/gate-password.txt")
ERROR_PAGE=$ETC_DIR/www/50x.html
VHOST=$NGINX_DIR/sites-available/familytree
VHOST_LINK=$NGINX_DIR/sites-enabled/familytree
CERT_DIR=$LE_DIR/live/$CERT_NAME

# The nginx files are installed exactly as they are in the repo unless a path
# or address above differs from the default; then, and only then, the default
# string is replaced on the way in.
SED_RULES=()
# (No value that reaches these can contain the '|' delimiter: see the checks above.)
sed_pat() { printf '%s' "$1" | sed 's/[][\.*^$]/\\&/g'; }
sed_rep() { printf '%s' "$1" | sed 's/[\&]/\\&/g'; }
add_rule() { [[ $1 == "$2" ]] || SED_RULES+=(-e "s|$(sed_pat "$1")|$(sed_rep "$2")|g"); }
add_rule "$D_ETC/"              "$ETC_DIR/"
add_rule "$D_LE/"               "$LE_DIR/"
add_rule "$D_LOG/"              "$LOG_DIR/"
add_rule "root $D_WEBROOT;"     "root $WEBROOT;"
add_rule "http://$D_UPSTREAM;"  "http://$UPSTREAM;"
if [[ -n $SB ]]; then
  add_rule 'listen 80;'                 "listen 127.0.0.1:$HTTP_PORT;"
  add_rule 'listen [::]:80;'            "listen [::1]:$HTTP_PORT;"
  add_rule 'listen 443 ssl http2;'      "listen 127.0.0.1:$HTTPS_PORT ssl http2;"
  add_rule 'listen [::]:443 ssl http2;' "listen [::1]:$HTTPS_PORT ssl http2;"
fi

# ---------------------------------------------------------------------------
# The site's names (FT_HOST, optional FT_ALIAS_HOST) and time zone
# ---------------------------------------------------------------------------
CANON_HOST=''      # the site
ALIAS_HOST=''      # optional name that forwards to it ('' = none)
SITE_NAMES=()      # CANON_HOST, then ALIAS_HOST if there is one
SITE_FROM=''       # "environment" or the site.env path
SITE_FILE_HOST=''  # what site.env says, if it exists
SITE_FILE_ALIAS=''

host_ok() { # a plain DNS name with at least one dot, lower case, no port
  [[ ${#1} -le 253 && $1 =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$ ]]
}
site_env_value() { # <name> -> its value in site.env (last line wins, as in compose)
  sed -n "s/^$1=\(.*\)\$/\1/p" "$SITE_ENV" | tail -n 1
}

# Fills CANON_HOST, ALIAS_HOST and SITE_NAMES from the environment, else from
# site.env. Returns 1 if neither has a name. Never sources the file.
load_site() {
  SITE_FILE_HOST=''; SITE_FILE_ALIAS=''
  if [[ -f $SITE_ENV ]]; then
    SITE_FILE_HOST=$(site_env_value FT_HOST)
    SITE_FILE_ALIAS=$(site_env_value FT_ALIAS_HOST)
    [[ -n $SITE_FILE_HOST ]] || die "$SITE_ENV has no FT_HOST= line. Run the 'dirs' stage with FT_HOST=<name> to write it again."
  fi
  if [[ -n ${FT_HOST:-} ]]; then
    CANON_HOST=${FT_HOST,,}
    ALIAS_HOST=${FT_ALIAS_HOST:-}
    ALIAS_HOST=${ALIAS_HOST,,}
    SITE_FROM=environment
  elif [[ -n ${FT_ALIAS_HOST:-} ]]; then
    die "FT_ALIAS_HOST is set but FT_HOST is not: the alias only forwards to FT_HOST, so give both"
  elif [[ -n $SITE_FILE_HOST ]]; then
    CANON_HOST=$SITE_FILE_HOST
    ALIAS_HOST=$SITE_FILE_ALIAS
    SITE_FROM=$SITE_ENV
  else
    return 1
  fi
  host_ok "$CANON_HOST" || die "FT_HOST ($SITE_FROM): '$CANON_HOST' is not a plain host name such as csaladfa.example.org"
  if [[ -n $ALIAS_HOST ]]; then
    host_ok "$ALIAS_HOST" || die "FT_ALIAS_HOST ($SITE_FROM): '$ALIAS_HOST' is not a plain host name such as family.example.org"
    [[ $ALIAS_HOST != "$CANON_HOST" ]] || die "FT_ALIAS_HOST must differ from FT_HOST (leave it empty for a single name)"
  fi
  SITE_NAMES=("$CANON_HOST")
  [[ -z $ALIAS_HOST ]] || SITE_NAMES+=("$ALIAS_HOST")
  return 0
}

# For every stage that works with the names. `dirs` writes site.env; the
# others take the names from it and refuse a different FT_HOST/FT_ALIAS_HOST
# in the environment (the container and nginx must agree).
require_site() { # <stage>
  if ! load_site; then
    die "the site's name is not known yet: FT_HOST is not set and $SITE_ENV does not exist.
Run the first stage with it, for example:
    sudo FT_HOST=csaladfa.example.org FT_ALIAS_HOST=family.example.org FT_TZ=Europe/Budapest deploy/install.sh dirs
(FT_ALIAS_HOST is optional: leave it out for a site with one name. FT_TZ is the
app's time zone; without it the one already in site.env is kept, else this
machine's /etc/timezone, else UTC.)"
  fi
  [[ $1 == dirs ]] && return 0
  [[ -f $SITE_ENV ]] || die "no $SITE_ENV: run the 'dirs' stage first (with FT_HOST=$CANON_HOST${ALIAS_HOST:+ FT_ALIAS_HOST=$ALIAS_HOST})"
  if [[ $CANON_HOST != "$SITE_FILE_HOST" || $ALIAS_HOST != "$SITE_FILE_ALIAS" ]]; then
    die "FT_HOST/FT_ALIAS_HOST in the environment ($CANON_HOST, ${ALIAS_HOST:-no alias}) differ from $SITE_ENV ($SITE_FILE_HOST, ${SITE_FILE_ALIAS:-no alias}).
To change the site's names, run the 'dirs' stage with the new values first; then recreate the container, then nginx-http, cert and nginx-https."
  fi
}

names_re() { # SITE_NAMES as an extended regex alternative, dots escaped
  local n out=''
  for n in "${SITE_NAMES[@]}"; do out+="${out:+|}${n//./\\.}"; done
  printf '%s' "$out"
}

# The nginx files in deploy/nginx are templates:
#   @@FT_HOST@@          the site's name
#   @@FT_ALIAS_HOST@@    the forwarding name
#   @@FT_SERVER_NAMES@@  both (or the site's name alone)
#   lines from "# @@FT_ALIAS_BEGIN@@" to "# @@FT_ALIAS_END@@" (comment lines)
#                        are kept only when there is an alias (the markers
#                        themselves always go)
render() { # <file> -> stdout
  local block=()
  if grep -q '@@FT_' -- "$1"; then
    [[ -n $CANON_HOST ]] || die "internal: $1 needs the site's names, which are not loaded"
    if [[ -n $ALIAS_HOST ]]; then
      block=(-e '/^# @@FT_ALIAS_\(BEGIN\|END\)@@/d')
    else
      block=(-e '/^# @@FT_ALIAS_BEGIN@@/,/^# @@FT_ALIAS_END@@/d')
    fi
    # Host names hold only [a-z0-9.-] (host_ok): safe in a sed replacement.
    sed "${block[@]}" \
        -e "s|@@FT_SERVER_NAMES@@|${SITE_NAMES[*]}|g" \
        -e "s|@@FT_HOST@@|$CANON_HOST|g" \
        -e "s|@@FT_ALIAS_HOST@@|$ALIAS_HOST|g" \
        "${SED_RULES[@]}" -- "$1"
  elif (( ${#SED_RULES[@]} )); then
    sed "${SED_RULES[@]}" -- "$1"
  else
    cat -- "$1"
  fi
}

# ---------------------------------------------------------------------------
# State for the current run
# ---------------------------------------------------------------------------
WORK=''            # private scratch folder (0700), removed on exit
TXN_OPEN=0         # 1 while nginx-relevant changes are written but not validated
TXN_PATHS=()       # paths saved for rollback, in the order they were touched
BASELINE_DONE=0
CHANGED=0          # 1 once anything nginx reads has changed in this run
RELOADED=0         # 1 once nginx was reloaded with this run's changes
CLEANUP_FILES=()   # probe files to remove on exit
NGINX_USER=''      # user of the nginx worker processes
NGINX_GROUP=''     # their group
NGINX_LOG_GROUP='' # group that may read log files (adm)
NGINX_T_OUT=''     # output of the last `nginx -t`
BASE_WARNINGS=''   # its [warn] lines before this run changed anything
BASELINE_REPAIRS='' # a file of ours whose absence may fail the first nginx -t,
                    # because this stage is about to put it back
BASELINE_BROKEN=0  # 1 if the first nginx -t failed for exactly that reason
OTHER_NOTE_SHOWN=0 # the "no other-sites hook" line is said once per run

on_exit() {
  local rc=$? f
  trap - EXIT
  if (( TXN_OPEN )) && (( ${#TXN_PATHS[@]} )); then
    loud "install.sh stopped before its nginx change was validated." \
         "Rolling this run's own files back."
    txn_rollback
    if (( RELOADED )); then
      if nginx_test; then nginx_reload || true; fi
    fi
    (( rc != 0 )) || rc=1
  fi
  for f in "${CLEANUP_FILES[@]}"; do rm -f -- "$f"; done
  [[ -z $WORK ]] || rm -rf -- "$WORK"
  exit "$rc"
}

begin() { # common start for every stage that is not `help`
  local need
  if [[ -z $SB ]] && (( EUID != 0 )); then die "run this with sudo (stage: $1)"; fi
  for need in curl openssl nginx sed grep awk stat mktemp flock df cmp comm sort head tr od paste cut find timeout; do
    command -v "$need" >/dev/null 2>&1 || die "missing command: $need"
  done
  [[ -d $RUN_DIR ]] || die "no $RUN_DIR"
  if [[ -n ${FT_OTHER_SITES_CHECK:-} ]]; then other_check_usable || true; fi
  if [[ -e $OTHERS_REQUIRED || -L $OTHERS_REQUIRED ]] && ! other_check_usable; then
    case $1 in
      status|dirs) ;;
      disable)
        loud "$OTHERS_REQUIRED says this host serves other sites, but there is no usable" \
             "other-sites hook (${OTHER_CHECK:-check-other-sites.sh}: missing or not executable)." \
             "disable goes on without it (it is the way out); check the other sites by hand." ;;
      *)
        die "$OTHERS_REQUIRED says this host serves other sites and needs the other-sites hook,
but ${OTHER_CHECK:-check-other-sites.sh} is missing or not executable. Nothing was changed.
Put the hook back (or name it with FT_OTHER_SITES_CHECK=<path>), or make it executable.
Only if this host no longer serves any other site: delete $OTHERS_REQUIRED." ;;
    esac
  fi
  exec 9>"$RUN_DIR/familytree-install.lock"
  flock -n 9 || die "another install.sh is running (lock: $RUN_DIR/familytree-install.lock)"
  WORK=$(mktemp -d "$RUN_DIR/familytree-install.XXXXXX")
  mkdir "$WORK/txn"
  trap on_exit EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM

  local min_gb=${FT_MIN_FREE_GB:-4} free_kb
  [[ $min_gb =~ ^[0-9]+$ ]] || die "FT_MIN_FREE_GB must be a whole number"
  free_kb=$(df -Pk / | awk 'NR==2 {print $4}')
  if [[ $1 != status ]] && (( free_kb < min_gb * 1024 * 1024 )); then
    die "only $(( free_kb / 1024 )) MB free on /; the floor is ${min_gb} GB. Nothing was changed."
  fi

  NGINX_USER=${FT_NGINX_USER:-}
  if [[ -z $NGINX_USER && -r $NGINX_DIR/nginx.conf ]]; then
    NGINX_USER=$(sed -n 's/^[[:space:]]*user[[:space:]]\{1,\}\([A-Za-z0-9._-]\{1,\}\).*;.*$/\1/p' "$NGINX_DIR/nginx.conf" | head -n 1)
  fi
  NGINX_USER=${NGINX_USER:-www-data}
  NGINX_GROUP=${FT_NGINX_GROUP:-}
  if [[ -z $NGINX_GROUP && -r $NGINX_DIR/nginx.conf ]]; then
    # `user name group;` (the group is optional and then equals the user's own)
    NGINX_GROUP=$(sed -n 's/^[[:space:]]*user[[:space:]]\{1,\}[A-Za-z0-9._-]\{1,\}[[:space:]]\{1,\}\([A-Za-z0-9._-]\{1,\}\)[[:space:]]*;.*$/\1/p' "$NGINX_DIR/nginx.conf" | head -n 1)
  fi
  if [[ -z $SB ]]; then
    id -u "$NGINX_USER" >/dev/null 2>&1 || die "nginx user '$NGINX_USER' does not exist (set FT_NGINX_USER)"
    NGINX_GROUP=${NGINX_GROUP:-$(id -gn "$NGINX_USER")}
    getent group "$NGINX_GROUP" >/dev/null 2>&1 || die "nginx group '$NGINX_GROUP' does not exist (set FT_NGINX_GROUP)"
    if getent group adm >/dev/null 2>&1; then NGINX_LOG_GROUP=adm; else NGINX_LOG_GROUP=$NGINX_GROUP; fi
  else
    NGINX_GROUP=${NGINX_GROUP:-$NGINX_USER}
    NGINX_LOG_GROUP=adm
  fi
}

# ---------------------------------------------------------------------------
# Ownership helpers
# ---------------------------------------------------------------------------
owner_ids() { # <user> <group> -> "uid:gid"
  local u=$1 g=$2
  if [[ -n $SB ]]; then printf '%s:%s' "$(id -u)" "$(id -g)"; return 0; fi
  [[ $u =~ ^[0-9]+$ ]] || u=$(id -u "$u")
  if [[ ! $g =~ ^[0-9]+$ ]]; then g=$(getent group "$g" | cut -d: -f3); fi
  [[ -n $u && -n $g ]] || die "cannot resolve owner $1:$2"
  printf '%s:%s' "$u" "$g"
}

mode_of() { local m; m=$(stat -c '%a' -- "$1"); printf '%04d' "$((10#$m))"; }

# ---------------------------------------------------------------------------
# "Is it ours?" Every write and delete goes through this.
# ---------------------------------------------------------------------------
assert_ours() { # <path>: absent, or a regular file with the marker near its top
  local p=$1
  if [[ -L $p ]]; then die "refusing to touch $p: it is a symbolic link"; fi
  if [[ ! -e $p ]]; then return 0; fi
  [[ -f $p ]] || die "refusing to touch $p: not a regular file"
  if ! head -n 5 -- "$p" | grep -qF -- "$MARKER"; then
    die "refusing to touch $p: it exists and has no '$MARKER' line, so it is not this project's file"
  fi
}

ensure_dir() { # <path> <mode> <user> <group>: one of OUR folders
  local p=$1 mode=$2 ids
  ids=$(owner_ids "$3" "$4")
  if [[ -L $p ]]; then die "refusing: $p is a symbolic link"; fi
  if [[ -e $p && ! -d $p ]]; then die "refusing: $p exists and is not a folder"; fi
  if [[ ! -d $p ]]; then
    mkdir -- "$p"
    say "created  $p"
  fi
  if [[ $(stat -c '%u:%g' -- "$p") != "$ids" ]]; then chown -- "$ids" "$p"; say "owner    $p -> $3:$4"; fi
  if [[ $(mode_of "$p") != "$mode" ]]; then chmod -- "$mode" "$p"; say "mode     $p -> $mode"; fi
}

ensure_shared_dir() { # <path>: create if missing (0755, each level); never change an existing one
  local p=$1 parent
  [[ -d $p ]] && return 0
  if [[ -e $p || -L $p ]]; then die "refusing: $p exists and is not a folder"; fi
  parent=$(dirname -- "$p")
  ensure_shared_dir "$parent"
  mkdir -m 0755 -- "$p"
  say "created  $p"
}

# ---------------------------------------------------------------------------
# Transaction: remember what a path looked like before this run touched it
# ---------------------------------------------------------------------------
txn_begin() { TXN_OPEN=1; }

baseline() {
  (( BASELINE_DONE )) && return 0
  step "Before changing anything: nginx config test and the other sites"
  if ! nginx_test; then
    if [[ -n $BASELINE_REPAIRS && $NGINX_T_OUT == *"open() \"$BASELINE_REPAIRS\" failed (2: No such file or directory)"* ]]; then
      say "nginx -t fails because $BASELINE_REPAIRS is missing; this stage puts it back"
      BASELINE_BROKEN=1
    else
      own_files_hint
      die "the nginx configuration fails its test BEFORE any change by this script. Nothing was changed."
    fi
  fi
  BASE_WARNINGS=$(warn_lines)
  if ! check_others; then
    die "another site does not answer as recorded BEFORE any change by this script. Nothing was changed."
  fi
  BASELINE_DONE=1
}

# When `nginx -t` fails and the message names one of THIS project's files, say
# how to get out: the stages that need a passing test cannot do it themselves.
own_files_hint() {
  local ours="($ETC_DIR/|$CERT_DIR/|/snippets/familytree-[a-z]+\\.conf|/conf\\.d/30-familytree\\.conf|/sites-(enabled|available)/familytree)"
  grep -qE -- "$ours" <<<"$NGINX_T_OUT" || return 0
  loud "The nginx error above names one of THIS project's own files." \
       "  $SECRET_INC is missing:" \
       "      sudo deploy/install.sh secret     (puts it back, with the secret from proxy.env)" \
       "  anything else (certificate, a snippet, $ETC_DIR removed):" \
       "      sudo deploy/install.sh disable    (removes only sites-enabled/familytree, so" \
       "      nginx -t passes again for every site); then repair and run nginx-https"
}

txn_record() { # <path>
  local p=$1 i n
  (( TXN_OPEN )) || return 0
  baseline
  for i in "${TXN_PATHS[@]}"; do [[ $i == "$p" ]] && return 0; done
  n=${#TXN_PATHS[@]}
  if [[ -L $p ]]; then
    readlink -- "$p" > "$WORK/txn/$n.link"
  elif [[ -e $p ]]; then
    cp -a -- "$p" "$WORK/txn/$n.file"
  else
    : > "$WORK/txn/$n.absent"
  fi
  TXN_PATHS+=("$p")
}

txn_rollback() {
  local i p tmp
  for (( i = ${#TXN_PATHS[@]} - 1; i >= 0; i-- )); do
    p=${TXN_PATHS[i]}
    if [[ -e $WORK/txn/$i.absent ]]; then
      rm -f -- "$p" || warn "rollback: could not remove $p"
      say "rollback: removed  $p"
    elif [[ -e $WORK/txn/$i.link ]]; then
      ln -sfn -- "$(cat "$WORK/txn/$i.link")" "$p" || warn "rollback: could not restore link $p"
      say "rollback: restored $p (link)"
    else
      tmp=$(dirname -- "$p")/.familytree-rollback.$$
      if cp -a -- "$WORK/txn/$i.file" "$tmp" && mv -f -- "$tmp" "$p"; then
        say "rollback: restored $p"
      else
        rm -f -- "$tmp"; warn "rollback: could not restore $p"
      fi
    fi
  done
  TXN_PATHS=()
  TXN_OPEN=0
  CHANGED=0
}

txn_commit() { TXN_PATHS=(); TXN_OPEN=0; rm -f -- "$WORK"/txn/* 2>/dev/null || true; }

# ---------------------------------------------------------------------------
# Writing and removing managed files
# ---------------------------------------------------------------------------
put_file() { # <dest> <mode> <user> <group> <content-file>
  local dest=$1 mode=$2 ids src=$5 dir tmp
  ids=$(owner_ids "$3" "$4")
  assert_ours "$dest"
  head -n 5 -- "$src" | grep -qF -- "$MARKER" || die "internal: content for $dest has no '$MARKER' line"
  if [[ -f $dest ]] && cmp -s -- "$src" "$dest" \
     && [[ $(stat -c '%u:%g' -- "$dest") == "$ids" && $(mode_of "$dest") == "$mode" ]]; then
    say "ok       $dest"
    return 0
  fi
  txn_record "$dest"
  dir=$(dirname -- "$dest")
  # The temporary name must not match any nginx include glob (*.conf, sites-enabled/*).
  tmp=$(mktemp "$dir/.familytree-new.XXXXXX")
  cat -- "$src" > "$tmp"
  chown -- "$ids" "$tmp"
  chmod -- "$mode" "$tmp"
  mv -f -- "$tmp" "$dest"
  CHANGED=1
  say "wrote    $dest ($mode $3:$4)"
}

put_rendered() { # <dest> <mode> <user> <group> <path under deploy/>
  local out
  [[ -f $SRC/$5 ]] || die "missing source file: $SRC/$5"
  out=$(mktemp "$WORK/render.XXXXXX")
  render "$SRC/$5" > "$out"
  if grep -q '@@FT_' -- "$out"; then die "internal: deploy/$5 still has a @@FT_...@@ placeholder after rendering"; fi
  put_file "$1" "$2" "$3" "$4" "$out"
}

remove_managed() { # <path>
  local p=$1
  assert_ours "$p"
  [[ -e $p ]] || return 0
  txn_record "$p"
  rm -f -- "$p"
  CHANGED=1
  say "removed  $p"
}

link_vhost() {
  local want=../sites-available/familytree cur
  if [[ -L $VHOST_LINK ]]; then
    cur=$(readlink -- "$VHOST_LINK")
    if [[ $cur == "$want" || $cur == "$VHOST" ]]; then say "ok       $VHOST_LINK -> $cur"; return 0; fi
    die "refusing: $VHOST_LINK is a link to '$cur', which is not this project's vhost"
  fi
  if [[ -e $VHOST_LINK ]]; then die "refusing: $VHOST_LINK exists and is not a symbolic link"; fi
  txn_record "$VHOST_LINK"
  ln -s -- "$want" "$VHOST_LINK"
  CHANGED=1
  say "linked   $VHOST_LINK -> $want"
}

# ---------------------------------------------------------------------------
# nginx and the neighbours
# ---------------------------------------------------------------------------
nginx_test() { # runs nginx -t, shows its output, keeps it in NGINX_T_OUT
  local rc=0
  if [[ -n $SB ]]; then
    NGINX_T_OUT=$(nginx -t -c "$NGINX_DIR/nginx.conf" -p "$SB/" -e "$SB/var/log/nginx/error.log" 2>&1) || rc=1
  else
    NGINX_T_OUT=$(nginx -t 2>&1) || rc=1
  fi
  printf '%s\n' "$NGINX_T_OUT" >&2
  return "$rc"
}

warn_lines() { grep -F '[warn]' <<<"$NGINX_T_OUT" | sort -u || true; }

nginx_reload() {
  if [[ -n $SB ]]; then
    local pid=''
    [[ -s $RUN_DIR/nginx.pid ]] && pid=$(cat "$RUN_DIR/nginx.pid")
    if [[ -n $pid ]] && kill -0 "$pid" 2>/dev/null; then
      nginx -s reload -c "$NGINX_DIR/nginx.conf" -p "$SB/" -e "$SB/var/log/nginx/error.log" || return 1
      say "reloaded sandbox nginx (pid $pid)"
    else
      say "sandbox nginx is not running; reload skipped"
    fi
  elif command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet nginx; then
    systemctl reload nginx || return 1
    systemctl is-active --quiet nginx || return 1
    say "reloaded nginx (systemctl reload nginx)"
  else
    nginx -s reload || return 1
    say "reloaded nginx (nginx -s reload)"
  fi
  RELOADED=1
  sleep 1
}

# The optional other-sites hook (see the header): FT_OTHER_SITES_CHECK, else
# check-other-sites.sh next to this script. A sandbox run has a default hook
# only in an FT_SANDBOX_SRC tree, never the repository's own.
OTHER_CHECK=''
if [[ -n ${FT_OTHER_SITES_CHECK:-} ]]; then
  OTHER_CHECK=$FT_OTHER_SITES_CHECK
  [[ $OTHER_CHECK == /* ]] || OTHER_CHECK=$PWD/$OTHER_CHECK
elif [[ -z $SB ]]; then
  OTHER_CHECK=$SELF_DIR/check-other-sites.sh
elif [[ -n ${FT_SANDBOX_SRC:-} ]]; then
  OTHER_CHECK=$SRC/check-other-sites.sh
fi

other_check_usable() {
  if [[ -n ${FT_OTHER_SITES_CHECK:-} && ! ( -f $OTHER_CHECK && -x $OTHER_CHECK ) ]]; then
    die "FT_OTHER_SITES_CHECK=$FT_OTHER_SITES_CHECK is not an executable file. Nothing was changed."
  fi
  [[ -n $OTHER_CHECK && -f $OTHER_CHECK && -x $OTHER_CHECK ]]
}

check_others_once() {
  if other_check_usable; then
    "$OTHER_CHECK" || return 1
    return 0
  fi
  if (( ! OTHER_NOTE_SHOWN )); then
    OTHER_NOTE_SHOWN=1
    if [[ -e $OTHERS_REQUIRED || -L $OTHERS_REQUIRED ]]; then
      say "other sites: NOT CHECKED, although $OTHERS_REQUIRED says this host needs it (no usable ${OTHER_CHECK:-check-other-sites.sh})"
    elif [[ -n $OTHER_CHECK && -e $OTHER_CHECK ]]; then
      say "other sites: not checked ($OTHER_CHECK is not executable; the hook is optional)"
    else
      say "other sites: not checked (no ${OTHER_CHECK:-check-other-sites.sh}; the hook is optional, see 'install.sh help')"
    fi
  fi
  return 0
}

check_others() { # one retry, so a single slow answer is not mistaken for damage
  check_others_once && return 0
  say "other-sites check failed once; trying again in 5 seconds"
  sleep 5
  check_others_once || return 1
}

# Validate and activate whatever this stage wrote. Rolls back on any doubt.
nginx_apply() {
  if (( ! CHANGED )); then
    say "nothing changed; nginx was not reloaded"
    txn_commit
    return 0
  fi
  step "nginx -t with the new files"
  if ! nginx_test; then
    loud "nginx -t FAILED with this stage's files. Rolling them back; nginx was NOT reloaded."
    txn_rollback
    step "nginx -t after rollback"
    nginx_test || loud "nginx -t still fails after rollback: look at the output above."
    die "nginx -t failed; this stage's changes were rolled back"
  fi
  # nginx only WARNS when two vhosts claim one name on one port, and then
  # ignores one of them. That must never be how this site meets a neighbour.
  local new_warnings conflicts
  new_warnings=$(comm -13 <(printf '%s\n' "$BASE_WARNINGS") <(warn_lines))
  conflicts=$(grep 'conflicting server name' <<<"$new_warnings" || true)
  if (( BASELINE_BROKEN )); then
    # The first test stopped at the missing file, so its warnings are not a
    # complete "before" list: only a conflict over our own names counts.
    conflicts=$(grep -E "\"($(names_re))\"" <<<"$conflicts" || true)
  fi
  if [[ -n $conflicts ]]; then
    loud "nginx -t passes, but a server name now CONFLICTS with another vhost." \
         "Rolling this stage's files back; nginx was NOT reloaded."
    txn_rollback
    die "server name conflict with an existing vhost; this stage's changes were rolled back"
  fi
  if [[ -n $new_warnings ]]; then
    say "note: nginx -t passes with warnings that were not there before this change (shown above)"
  fi
  step "Reload nginx"
  if ! nginx_reload; then
    loud "nginx reload FAILED. Rolling this stage's files back."
    txn_rollback
    if nginx_test; then nginx_reload || true; fi
    die "nginx reload failed; this stage's changes were rolled back"
  fi
  step "The other sites, after the reload"
  if ! check_others; then
    loud "ANOTHER SITE ANSWERS DIFFERENTLY AFTER THIS CHANGE." \
         "Rolling this stage's files back and reloading nginx again."
    txn_rollback
    if nginx_test && nginx_reload; then
      step "The other sites, after the rollback"
      check_others || loud "The other sites STILL differ after the rollback: the cause is probably elsewhere. Investigate now."
    else
      loud "Could not reload nginx after the rollback. Investigate now."
    fi
    die "another site changed after the reload; this stage's changes were rolled back"
  fi
  txn_commit
}

# No ft_* name of ours may already be used by somebody else's nginx file: two
# maps for one variable do not fail `nginx -t`, the later one silently wins.
assert_names_free() {
  local names pattern hits
  names=$(grep -ohE '(\$\{?|\?<|zone=|log_format +|shared:)ft_[a-z0-9_]+' \
            "$SRC/nginx/conf.d/30-familytree.conf" "$SRC/nginx/snippets/familytree-tls.conf" \
          | grep -oE 'ft_[a-z0-9_]+' | sort -u | paste -sd'|' -)
  [[ -n $names ]] || die "internal: found no ft_* names in the source files"
  pattern="($names)"
  hits=$(grep -RIlwE --exclude='30-familytree.conf' --exclude='familytree' \
              --exclude='familytree-*.conf' --exclude='.familytree-*' \
              -e "$pattern" "$NGINX_DIR" 2>/dev/null || true)
  if [[ -n $hits ]]; then
    die "these nginx files already use one of our ft_* names (${names//|/, }); refusing to define them twice:
$hits"
  fi
}

# ---------------------------------------------------------------------------
# Probes against the local nginx (loopback, real host names)
# ---------------------------------------------------------------------------
http_get() { # <host> <path> -> "code redirect_url"; body in $WORK/body
  curl -sS -m 15 -o "$WORK/body" -w '%{http_code} %{redirect_url}' \
       --resolve "$1:$HTTP_PORT:127.0.0.1" "http://$1:$HTTP_PORT$2" 2>"$WORK/curl.err" || true
}

https_get() { # <host> <path> [extra curl args...] -> "code redirect_url"; headers in $WORK/hdr
  local host=$1 path=$2; shift 2
  local ca=()
  [[ -n $SB ]] && ca=(--cacert "$CERT_DIR/fullchain.pem")
  curl -sS -m 15 -o "$WORK/body" -D "$WORK/hdr" -w '%{http_code} %{redirect_url}' "${ca[@]}" "$@" \
       --resolve "$host:$HTTPS_PORT:127.0.0.1" "https://$host:$HTTPS_PORT$path" 2>"$WORK/curl.err" || true
}

verify_http() {
  local token file host out rc=0
  step "Check the :80 server (through nginx on loopback)"
  ensure_shared_dir "$WEBROOT/.well-known/acme-challenge"
  token=familytree-probe-$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')
  file=$WEBROOT/.well-known/acme-challenge/$token
  CLEANUP_FILES+=("$file")
  printf '%s\n' "$token" > "$file"
  chmod 0644 -- "$file"
  for host in "${SITE_NAMES[@]}"; do
    out=$(http_get "$host" "/.well-known/acme-challenge/$token")
    if [[ ${out%% *} == 200 && $(cat "$WORK/body") == "$token" ]]; then
      say "ok    http://$host/.well-known/acme-challenge/<probe>      200, token served"
    else
      say "FAIL  http://$host/.well-known/acme-challenge/<probe>      got '$out' $(cat "$WORK/curl.err")"; rc=1
    fi
    out=$(http_get "$host" "/.well-known/acme-challenge/familytree-no-such-token")
    if [[ ${out%% *} == 404 ]]; then
      say "ok    http://$host/.well-known/acme-challenge/<unknown>    404"
    else
      say "FAIL  http://$host/.well-known/acme-challenge/<unknown>    got '$out', want 404"; rc=1
    fi
    out=$(http_get "$host" "/some/page?x=1")
    if [[ $out == "301 https://$host/some/page?x=1" ]]; then
      say "ok    http://$host/some/page?x=1                           $out"
    else
      say "FAIL  http://$host/some/page?x=1                           got '$out', want '301 https://$host/some/page?x=1'"; rc=1
    fi
  done
  rm -f -- "$file"
  return "$rc"
}

tls_try() { # <server name> <openssl s_client options...>: true if the handshake completes
  local name=$1; shift
  timeout 10 openssl s_client -connect "127.0.0.1:$HTTPS_PORT" -servername "$name" "$@" </dev/null >/dev/null 2>&1
}

# True once the full vhost is enabled: only then does nginx read the files in
# /etc/familytree, so only then do changes to them need nginx -t and a reload.
https_vhost_enabled() {
  [[ -L $VHOST_LINK && -f $VHOST ]] && grep -q '^# familytree-variant: https' "$VHOST"
}

verify_https() {
  local out rc=0 code
  step "Check the :443 servers (through nginx on loopback)"
  if [[ -n $ALIAS_HOST ]]; then
    out=$(https_get "$ALIAS_HOST" "/some/page?x=1")
    if [[ $out == "302 https://$CANON_HOST/some/page?x=1&lang=en" ]]; then
      say "ok    https://$ALIAS_HOST/some/page?x=1   $out"
    else
      say "FAIL  https://$ALIAS_HOST/some/page?x=1   got '$out' $(cat "$WORK/curl.err")"; rc=1
    fi
    out=$(https_get "$ALIAS_HOST" "/")
    if [[ $out == "302 https://$CANON_HOST/?lang=en" ]]; then
      say "ok    https://$ALIAS_HOST/                $out"
    else
      say "FAIL  https://$ALIAS_HOST/                got '$out'"; rc=1
    fi
    if grep -qi '^strict-transport-security: max-age=[0-9]*$' <(tr -d '\r' < "$WORK/hdr"); then
      say "ok    https://$ALIAS_HOST/                HSTS present, no includeSubDomains"
    else
      say "FAIL  https://$ALIAS_HOST/                HSTS header missing or not as intended"; rc=1
    fi
  fi

  out=$(https_get "$CANON_HOST" "/healthz")
  code=${out%% *}
  case $code in
    200) say "ok    https://$CANON_HOST/healthz         200 (app is answering)" ;;
    403) say "FAIL  https://$CANON_HOST/healthz         403: the app refused nginx's secret header. The container is"
         say "      running with a different FT_PROXY_SECRET: sudo docker compose config -q && sudo docker compose up -d --force-recreate"; rc=1 ;;
    502|503|504)
         say "note  https://$CANON_HOST/healthz         $code: the vhost works, but the app is not healthy on $UPSTREAM"
         say "      (build and start it in the repository root: make image && sudo docker compose up -d)" ;;
    *)   say "FAIL  https://$CANON_HOST/healthz         got '$out' $(cat "$WORK/curl.err")"; rc=1 ;;
  esac
  if grep -qi '^strict-transport-security: max-age=[0-9]*$' <(tr -d '\r' < "$WORK/hdr"); then
    say "ok    https://$CANON_HOST/healthz         HSTS present, no includeSubDomains"
  else
    say "FAIL  https://$CANON_HOST/healthz         HSTS header missing or not as intended"; rc=1
  fi

  # On a shared :443 the protocol versions are those of the host's default
  # server, not of our snippet (see snippets/familytree-tls.conf). What keeps
  # TLS 1.0/1.1 and the old cipher suites away from these names is OUR cipher
  # list, so that is checked by itself as well: a TLS 1.2 client that offers
  # only CBC suites must be refused.
  local v cbc='ECDHE-ECDSA-AES256-SHA384:ECDHE-RSA-AES256-SHA384:ECDHE-ECDSA-AES128-SHA256:ECDHE-RSA-AES128-SHA256:ECDHE-ECDSA-AES256-SHA:ECDHE-RSA-AES256-SHA:ECDHE-ECDSA-AES128-SHA:ECDHE-RSA-AES128-SHA'
  for v in 1.0:-tls1 1.1:-tls1_1; do
    if tls_try "$CANON_HOST" "${v#*:}" -cipher 'ALL:@SECLEVEL=0'; then
      say "FAIL  TLS ${v%%:*} handshake to $CANON_HOST was ACCEPTED"; rc=1
    else
      say "ok    TLS ${v%%:*} handshake to $CANON_HOST refused"
    fi
  done
  if ! openssl ciphers -s -tls1_2 "$cbc:@SECLEVEL=0" >/dev/null 2>&1; then
    say "note  this openssl has no CBC cipher suites to offer; the cipher-list check is skipped"
  elif tls_try "$CANON_HOST" -tls1_2 -cipher "$cbc:@SECLEVEL=0"; then
    say "FAIL  TLS 1.2 with a CBC cipher suite was ACCEPTED by $CANON_HOST: the ssl_ciphers line of"
    say "      snippets/familytree-tls.conf is not in effect, and it is what keeps TLS 1.0/1.1 out"; rc=1
  else
    say "ok    TLS 1.2 with only CBC cipher suites refused by $CANON_HOST (our AEAD-only list is in effect)"
  fi
  if tls_try "$CANON_HOST" -tls1_2; then
    say "ok    TLS 1.2 handshake to $CANON_HOST accepted"
  else
    say "FAIL  TLS 1.2 handshake to $CANON_HOST failed"; rc=1
  fi
  return "$rc"
}

# ---------------------------------------------------------------------------
# Certificate helpers
# ---------------------------------------------------------------------------
cert_has_names() { # every one of SITE_NAMES
  local san n
  [[ -s $CERT_DIR/fullchain.pem && -s $CERT_DIR/privkey.pem ]] || return 1
  san=$(openssl x509 -in "$CERT_DIR/fullchain.pem" -noout -ext subjectAltName 2>/dev/null) || return 1
  san=" ${san//,/ } "
  for n in "${SITE_NAMES[@]}"; do [[ $san == *" DNS:$n "* ]] || return 1; done
}

cert_fresh() { # every name, and more than 30 days left
  cert_has_names || return 1
  openssl x509 -in "$CERT_DIR/fullchain.pem" -noout -checkend $(( 30 * 86400 )) >/dev/null 2>&1
}

# ---------------------------------------------------------------------------
# Stages
# ---------------------------------------------------------------------------
# Root (nginx, logrotate, this script) opens files in the log folder by name.
# Anything there that is not a plain regular file with a single name could
# make root write somewhere else, so it is refused, never followed or removed.
log_dir_must_be_plain() {
  local odd
  odd=$(find "$LOG_DIR" -mindepth 1 \( ! -type f -o -links +1 \) -print 2>/dev/null | head -n 5)
  [[ -z $odd ]] && return 0
  die "refusing: $LOG_DIR holds something that is not a plain file (a symbolic link, a folder, a hard link):
$odd
nginx and logrotate, running as root, would follow it. Look at it and remove it by hand, then run this stage again."
}

# site.env: the site's own settings for docker compose (env_file) and for the
# later stages of this script. Not secret, so 0644.
write_site_env() {
  local tz='' tz_from='' tmp before='' existed=0
  [[ -f $SITE_ENV ]] && existed=1
  if [[ -n ${FT_TZ:-} ]]; then
    tz=$FT_TZ; tz_from='FT_TZ'
  elif (( existed )); then
    tz=$(site_env_value TZ); tz_from=$SITE_ENV
  fi
  if [[ -z $tz && -r $SB/etc/timezone ]]; then
    tz=$(head -n 1 "$SB/etc/timezone"); tz_from="this machine's /etc/timezone"
  fi
  if [[ -z $tz ]]; then tz=UTC; tz_from='the default'; fi
  [[ $tz =~ ^[A-Za-z0-9._+-]+(/[A-Za-z0-9._+-]+)*$ ]] || die "FT_TZ: '$tz' is not a time zone name such as Europe/Budapest or UTC"
  assert_ours "$SITE_ENV"
  [[ -f $SITE_ENV ]] && before=$(cat -- "$SITE_ENV")
  tmp=$(mktemp "$WORK/site.XXXXXX")
  {
    printf '# %s (written by deploy/install.sh dirs). Not secret: root 0644.\n' "$MARKER"
    printf '# The site'"'"'s settings, read by docker compose (env_file) and by install.sh.\n'
    printf '# Change them with the dirs stage (FT_HOST, FT_ALIAS_HOST, FT_TZ), not here.\n'
    printf 'FT_HOST=%s\n' "$CANON_HOST"
    printf 'FT_ALIAS_HOST=%s\n' "$ALIAS_HOST"
    printf 'FT_HOSTS=%s\n' "$(IFS=,; printf '%s' "${SITE_NAMES[*]}")"
    printf 'FT_PUBLIC_URL=https://%s\n' "$CANON_HOST"
    printf 'TZ=%s\n' "$tz"
  } > "$tmp"
  put_file "$SITE_ENV" 0644 root root "$tmp"
  if [[ -n $before && $before != "$(cat -- "$tmp")" ]]; then
    say "site.env changed. Recreate the container to pick it up (in the repository root):"
    say "        sudo docker compose config -q && sudo docker compose up -d --force-recreate"
    if [[ $before != *"FT_HOST=$CANON_HOST"$'\n'"FT_ALIAS_HOST=$ALIAS_HOST"$'\n'* ]]; then
      say "        The names changed too: then run nginx-http, cert and nginx-https."
    fi
  fi
  rm -f -- "$tmp"
  say "site:    ${SITE_NAMES[*]} (${ALIAS_HOST:+$ALIAS_HOST forwards to $CANON_HOST; }time zone $tz)"
  say "time zone: $tz (from $tz_from)"
  if (( ! existed )) && [[ $tz_from != FT_TZ ]]; then
    # The first site.env decides the app's time zone; a guess must not pass
    # unnoticed (an older install may have run with another zone).
    loud "The app's time zone is $tz, taken from $tz_from: FT_TZ was not set." \
         "If that is not the zone the site should use (e.g. the one it ran with" \
         "so far), run this stage again with FT_TZ=<zone>, e.g. FT_TZ=Europe/Budapest," \
         "BEFORE the container is next (re)created."
  fi
}

# A host with a usable other-sites hook keeps needing one (see the header).
require_others_if_hook() {
  local tmp
  other_check_usable || return 0
  tmp=$(mktemp "$WORK/req.XXXXXX")
  {
    printf '# %s (written by deploy/install.sh dirs, because %s was found).\n' "$MARKER" "$OTHER_CHECK"
    printf '# While this file exists, install.sh refuses to change nginx without a usable\n'
    printf '# other-sites hook. Delete it only when this host serves no other site.\n'
  } > "$tmp"
  put_file "$OTHERS_REQUIRED" 0644 root root "$tmp"
  rm -f -- "$tmp"
}

stage_dirs() {
  local f ids tmp
  step "Folders"
  ensure_shared_dir "$(dirname -- "$SRV_DIR")"
  ensure_dir "$SRV_DIR"          0700 root root
  ensure_dir "$SRV_DIR/data"     0700 "$APP_UID" "$APP_GID"
  ensure_dir "$SRV_DIR/backups"  0700 root root
  # 0711: root-only files inside stay private by their own 0600; other users
  # can reach a file they are allowed to read (the nginx worker: www/50x.html;
  # anybody: site.env) but cannot list what is here.
  ensure_dir "$ETC_DIR"          0711 root root
  ensure_dir "$ETC_DIR/www"      0755 root root
  put_rendered "$ERROR_PAGE"     0644 root root www/50x.html
  write_site_env
  require_others_if_hook

  [[ -d $(dirname -- "$LOG_DIR") ]] || die "no $(dirname -- "$LOG_DIR"): is nginx installed?"
  # The log folder belongs to ROOT, and the nginx workers only pass through it
  # by their group (0710: no listing, and no access at all for anybody else;
  # the access log holds the family's addresses). It must never be writable by
  # the worker user: root creates and chowns files in it BY NAME (this script,
  # nginx's master on every log reopen, logrotate every night), so whoever can
  # write the folder can leave a symbolic link there and have root create a
  # file anywhere on the host and hand it over. On a shared host the worker
  # user may be one step from other web applications (a PHP-FPM pool, for
  # instance, often runs as it).
  # Workers still write the log FILES, which they own.
  ensure_dir "$LOG_DIR" 0710 root "$NGINX_GROUP"
  log_dir_must_be_plain
  ids=$(owner_ids "$NGINX_USER" "$NGINX_LOG_GROUP")
  for f in access.log error.log; do
    if [[ -e $LOG_DIR/$f ]]; then
      # A regular file with one name (checked above) in a root-only folder.
      if [[ $(stat -c '%u:%g' -- "$LOG_DIR/$f") != "$ids" ]]; then chown -- "$ids" "$LOG_DIR/$f"; say "owner    $LOG_DIR/$f -> $NGINX_USER:$NGINX_LOG_GROUP"; fi
      if [[ $(mode_of "$LOG_DIR/$f") != 0640 ]]; then chmod 0640 -- "$LOG_DIR/$f"; say "mode     $LOG_DIR/$f -> 0640"; fi
      continue
    fi
    # Made under a temporary name, then given its real name with link(2),
    # which neither follows nor replaces anything already at that name.
    tmp=$(mktemp "$LOG_DIR/.familytree-new.XXXXXX")
    chown -- "$ids" "$tmp"
    chmod 0640 -- "$tmp"
    if ! ln -T -- "$tmp" "$LOG_DIR/$f" 2>/dev/null; then
      rm -f -- "$tmp"
      die "could not create $LOG_DIR/$f: something appeared under that name. Nothing was followed or overwritten; look at the folder."
    fi
    rm -f -- "$tmp"
    say "created  $LOG_DIR/$f"
  done
  ensure_shared_dir "$WEBROOT/.well-known/acme-challenge"
  say
  say "dirs: done"
}

stage_secret() {
  local secret='' tmp_env tmp_inc
  [[ -d $ETC_DIR ]] || die "run the 'dirs' stage first"
  step "Proxy secret (never printed)"
  assert_ours "$SECRET_ENV"
  assert_ours "$SECRET_INC"
  if [[ -f $SECRET_ENV && ${FT_ROTATE:-0} != 1 ]]; then
    secret=$(sed -n 's/^FT_PROXY_SECRET=\([0-9a-f]\{64\}\)$/\1/p' "$SECRET_ENV" | head -n 1)
    [[ -n $secret ]] || die "$SECRET_ENV exists but has no valid FT_PROXY_SECRET line. Fix it by hand, or run with FT_ROTATE=1 to make a new secret."
    say "keeping the existing secret in $SECRET_ENV"
  else
    secret=$(openssl rand -hex 32)
    [[ $secret =~ ^[0-9a-f]{64}$ ]] || die "could not generate a secret"
    if [[ -f $SECRET_ENV ]]; then say "making a NEW secret (FT_ROTATE=1)"; else say "making a new secret"; fi
  fi
  tmp_env=$(mktemp "$WORK/secret.XXXXXX")
  tmp_inc=$(mktemp "$WORK/secret.XXXXXX")
  {
    printf '# %s (written by deploy/install.sh secret). Root only. Read by docker compose (env_file).\n' "$MARKER"
    printf '# The same value is in %s for nginx.\n' "$D_ETC/nginx-proxy-secret.conf"
    printf 'FT_PROXY_SECRET=%s\n' "$secret"
  } > "$tmp_env"
  {
    printf '# %s (written by deploy/install.sh secret). Root only. Included by snippets/familytree-proxy.conf.\n' "$MARKER"
    printf 'proxy_set_header X-FT-Proxy-Secret "%s";\n' "$secret"
  } > "$tmp_inc"
  secret=''
  if https_vhost_enabled; then
    # The live vhost includes $SECRET_INC. If that file is gone, nginx -t fails
    # for the whole host and this stage is the repair, so that one failure
    # (and only that one) is accepted as the starting point.
    [[ -e $SECRET_INC ]] || BASELINE_REPAIRS=$SECRET_INC
    txn_begin
  fi
  put_file "$SECRET_ENV" 0600 root root "$tmp_env"
  put_file "$SECRET_INC" 0600 root root "$tmp_inc"
  rm -f -- "$tmp_env" "$tmp_inc"
  if (( ! CHANGED )); then
    say
    say "secret: unchanged"
    return 0
  fi
  if (( TXN_OPEN )); then
    nginx_apply
  else
    say "nginx does not read this file yet (the :443 vhost is not installed); no reload needed"
  fi
  say
  if (( BASELINE_BROKEN )) && [[ ${FT_ROTATE:-0} != 1 ]]; then
    say "secret: $SECRET_INC was missing and is back; nginx -t passes again."
    say "        If $SECRET_ENV was kept, the running container already has this secret."
    say "        Otherwise recreate it: sudo docker compose config -q && sudo docker compose up -d --force-recreate"
    return 0
  fi
  say "secret: written. The container must be (re)created to pick it up (in the repository root):"
  say "        sudo docker compose config -q && sudo docker compose up -d --force-recreate"
}

# The temporary password gate of older versions: its files are no longer
# read by anything (the vhost stopped including them), so they only go away.
remove_legacy_gate() {
  local f found=0
  for f in "${LEGACY_GATE[@]}"; do [[ -e $f || -L $f ]] && found=1; done
  (( found )) || return 0
  step "Files of the old temporary password gate (no longer used by nginx)"
  for f in "${LEGACY_GATE[@]}"; do remove_managed "$f"; done
}

# Vhosts written by older versions carried `include /etc/familytree/nginx-gate*.conf;`.
# The new vhost does not, so any file that wildcard matches stops being part of
# nginx's configuration when the vhost is replaced. nginx-gate.conf is the
# gate's own file (removed above); anything else matching was put there by
# hand, so it is listed and the stage refuses until someone has looked at it.
stray_gate_includes() { # -> such files, one per line, if the installed vhost includes them
  local f
  [[ -f $VHOST ]] && grep -q 'nginx-gate\*\.conf' -- "$VHOST" || return 0
  for f in "$ETC_DIR"/nginx-gate*.conf; do
    [[ -e $f || -L $f ]] || continue
    [[ $f == "$ETC_DIR/nginx-gate.conf" ]] && continue
    printf '%s\n' "$f"
  done
}

refuse_stray_gate_includes() {
  local stray
  stray=$(stray_gate_includes)
  [[ -z $stray ]] && return 0
  die "the installed vhost includes $ETC_DIR/nginx-gate*.conf (the password gate of an older version of this installer),
and these files match it although they are not the gate's own:
$stray
The new vhost no longer has that include, so whatever they configure would silently
stop applying. Look at them; move what is still wanted elsewhere and remove them,
then run this stage again. Nothing was changed."
}

nginx_layout_check() {
  local d
  for d in conf.d sites-available sites-enabled; do
    [[ -d $NGINX_DIR/$d ]] || die "no $NGINX_DIR/$d: this installer expects the Debian/Ubuntu nginx layout (conf.d/*.conf and sites-enabled/* included from nginx.conf)"
  done
  grep -Eq '^[[:space:]]*include[[:space:]].*conf\.d/\*\.conf' "$NGINX_DIR/nginx.conf" \
    || die "$NGINX_DIR/nginx.conf does not include conf.d/*.conf"
  grep -Eq '^[[:space:]]*include[[:space:]].*sites-enabled/\*' "$NGINX_DIR/nginx.conf" \
    || die "$NGINX_DIR/nginx.conf does not include sites-enabled/*"
  [[ -d $LOG_DIR && -f $ERROR_PAGE ]] || die "run the 'dirs' stage first"
}

install_common() { # http-level definitions and snippets, the same for both variants
  local s
  ensure_shared_dir "$NGINX_DIR/snippets"
  put_rendered "$NGINX_DIR/conf.d/30-familytree.conf" 0644 root root nginx/conf.d/30-familytree.conf
  for s in acme tls headers proxy; do
    put_rendered "$NGINX_DIR/snippets/familytree-$s.conf" 0644 root root "nginx/snippets/familytree-$s.conf"
  done
}

stage_nginx_http() {
  nginx_layout_check
  step "nginx: definitions, snippets and the :80 vhost"
  assert_names_free
  refuse_stray_gate_includes
  txn_begin
  install_common
  assert_ours "$VHOST"
  if [[ -f $VHOST ]] && grep -q '^# familytree-variant: https' "$VHOST" && [[ ${FT_FORCE_HTTP:-0} != 1 ]]; then
    say "ok       $VHOST is already the https vhost; left as it is (FT_FORCE_HTTP=1 to go back)"
  else
    put_rendered "$VHOST" 0644 root root nginx/sites-available/familytree-http
  fi
  link_vhost
  nginx_apply
  verify_http || die "the nginx files are installed and valid, but a :80 check above failed"
  say
  say "nginx-http: done"
}

stage_cert() {
  local args=()
  [[ -f $VHOST && -L $VHOST_LINK ]] || die "run the 'nginx-http' stage first"
  step "Certificate '$CERT_NAME' for ${SITE_NAMES[*]}"
  if cert_fresh; then
    say "certificate is present, covers every name and has more than 30 days left; nothing to do"
    openssl x509 -in "$CERT_DIR/fullchain.pem" -noout -enddate
    return 0
  fi
  # Prove the challenge path works locally before asking Let's Encrypt:
  # failed validations are rate limited per name.
  verify_http || die "the ACME path does not work locally; not asking Let's Encrypt"

  local n
  args=(certonly --webroot -w "$WEBROOT" --cert-name "$CERT_NAME")
  for n in "${SITE_NAMES[@]}"; do args+=(-d "$n"); done
  args+=(--non-interactive --keep-until-expiring --renew-with-new-domains)
  if [[ -n ${FT_LE_EMAIL:-} ]]; then args+=(--agree-tos -m "$FT_LE_EMAIL"); fi
  # Renewals must reload nginx. A host that already has a global deploy hook
  # needs nothing more; otherwise this certificate gets its own.
  if ! find "$LE_DIR/renewal-hooks/deploy" -maxdepth 1 -type f -perm -u+x 2>/dev/null | grep -q .; then
    args+=(--deploy-hook 'systemctl reload nginx')
  fi

  if [[ -n $SB ]]; then
    say "sandbox: certbot is not run. It would be called twice, first with --dry-run:"
    say "  certbot ${args[*]} --dry-run"
    say "  certbot ${args[*]}"
    say "sandbox: writing a self-signed stand-in certificate instead"
    mkdir -p -- "$CERT_DIR"
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 90 \
      -subj "/CN=$CANON_HOST" -addext "subjectAltName=DNS:$CANON_HOST${ALIAS_HOST:+,DNS:$ALIAS_HOST}" \
      -keyout "$CERT_DIR/privkey.pem" -out "$CERT_DIR/fullchain.pem" 2>/dev/null
  else
    command -v certbot >/dev/null 2>&1 || die "certbot is not installed"
    step "certbot --dry-run (Let's Encrypt staging; nothing is saved)"
    certbot "${args[@]}" --dry-run \
      || die "the certbot dry run failed; no certificate was requested. (On a host with no certbot account, set FT_LE_EMAIL.)"
    step "certbot (the real certificate)"
    certbot "${args[@]}" || die "certbot failed; see /var/log/letsencrypt/letsencrypt.log"
  fi
  cert_has_names || die "no certificate for ${SITE_NAMES[*]} at $CERT_DIR after certbot"
  openssl x509 -in "$CERT_DIR/fullchain.pem" -noout -subject -enddate -ext subjectAltName
  # certbot's hooks may have reloaded nginx; look at the neighbours once more.
  step "The other sites, after certbot"
  check_others || die "another site answers differently after certbot ran. This script changed no nginx file in this stage; investigate now."
  say
  say "cert: done (renewal: the host's certbot timer)"
}

stage_nginx_https() {
  nginx_layout_check
  cert_has_names || die "no certificate for ${SITE_NAMES[*]} at $CERT_DIR: run the 'cert' stage first"
  [[ -f $SECRET_INC ]] || die "no $SECRET_INC: run the 'secret' stage first"
  step "nginx: definitions, snippets and the full vhost (:80 + :443)"
  assert_names_free
  refuse_stray_gate_includes
  txn_begin
  install_common
  put_rendered "$VHOST" 0644 root root nginx/sites-available/familytree
  link_vhost
  nginx_apply
  verify_http  || die "the nginx files are installed and valid, but a :80 check above failed"
  verify_https || die "the nginx files are installed and valid, but a :443 check above failed"
  remove_legacy_gate
  say
  say "nginx-https: done"
}

# Back out. Removes only this project's sites-enabled link, so it also works
# when `nginx -t` fails BECAUSE of this project's vhost (a file it includes was
# deleted): the usual "the test must pass first" rule would make that state
# impossible to leave.
stage_disable() {
  local want=../sites-available/familytree cur pre_ok=1 others_ok=1
  step "Take the family-tree vhost out of nginx (only the sites-enabled link is removed)"
  if [[ ! -L $VHOST_LINK && ! -e $VHOST_LINK ]]; then
    say "$VHOST_LINK is not there: the site is not enabled. Nothing to do."
    return 0
  fi
  [[ -L $VHOST_LINK ]] || die "refusing: $VHOST_LINK exists and is not a symbolic link"
  cur=$(readlink -- "$VHOST_LINK")
  [[ $cur == "$want" || $cur == "$VHOST" ]] \
    || die "refusing: $VHOST_LINK is a link to '$cur', which is not this project's vhost"

  step "Before changing anything: nginx config test and the other sites"
  nginx_test || pre_ok=0
  BASE_WARNINGS=$(warn_lines)
  check_others || others_ok=0
  BASELINE_DONE=1

  txn_begin
  txn_record "$VHOST_LINK"
  rm -f -- "$VHOST_LINK"
  CHANGED=1
  say "removed  $VHOST_LINK"

  if (( pre_ok && others_ok )); then
    # Everything was healthy: the ordinary path, with its rollback.
    nginx_apply
  else
    (( pre_ok ))    || say "nginx -t fails with the vhost enabled (above); taking the vhost out is the repair"
    (( others_ok )) || warn "another site does not answer as recorded even BEFORE this change"
    step "nginx -t without the link"
    if ! nginx_test; then
      txn_rollback
      die "nginx -t still fails without this project's vhost, so the fault is not (only) in it. The link was put back; nothing was changed."
    fi
    # From here on the link stays out: the state before was the broken one.
    txn_commit
    step "Reload nginx"
    nginx_reload || die "nginx -t passes without the link, but the reload failed. The link stays removed; look at 'systemctl status nginx'."
    step "The other sites, after the reload"
    check_others || die "the vhost is disabled and nginx was reloaded, but another site does not answer as recorded. Investigate now; this project's vhost is no longer part of the configuration."
  fi
  remove_legacy_gate
  say
  say "disable: done. nginx no longer serves this site; no file of the site was removed."
  say "  enable again:          sudo deploy/install.sh nginx-https"
  say "  (without certificate:  sudo FT_FORCE_HTTP=1 deploy/install.sh nginx-http)"
  say "  remove the rest by hand, in this order: the familytree files in $NGINX_DIR"
  say "  (sites-available/familytree, snippets/familytree-*.conf, conf.d/30-familytree.conf),"
  say "  then $ETC_DIR, then: certbot delete --cert-name $CERT_NAME"
}

show_path() { # <path>: one line, never the contents
  local p=$1
  if [[ -L $p ]]; then
    printf '  %-58s -> %s\n' "$p" "$(readlink -- "$p")"
  elif [[ -e $p ]]; then
    printf '  %-58s %s %s\n' "$p" "$(mode_of "$p")" "$(stat -c '%U:%G' -- "$p")"
  else
    printf '  %-58s (absent)\n' "$p"
  fi
}

show_sync() { # <installed> <path under deploy/>
  local out
  if [[ ! -f $1 ]]; then printf '  %-58s (absent)\n' "$1"; return 0; fi
  out=$(mktemp "$WORK/render.XXXXXX")
  render "$SRC/$2" > "$out"
  if cmp -s -- "$out" "$1"; then
    printf '  %-58s %s %s  same as deploy/%s\n' "$1" "$(mode_of "$1")" "$(stat -c '%U:%G' -- "$1")" "$2"
  else
    printf '  %-58s %s %s  DIFFERS from deploy/%s\n' "$1" "$(mode_of "$1")" "$(stat -c '%U:%G' -- "$1")" "$2"
  fi
}

stage_status() {
  local a b s code site=0
  step "Site settings"
  show_path "$SITE_ENV"
  if load_site; then
    site=1
    say "  names: ${SITE_NAMES[*]} (from $SITE_FROM)"
    if [[ -n $ALIAS_HOST ]]; then say "  $ALIAS_HOST forwards to $CANON_HOST"; else say "  one name, no forwarding alias"; fi
    if [[ -f $SITE_ENV ]]; then
      [[ $CANON_HOST == "$SITE_FILE_HOST" && $ALIAS_HOST == "$SITE_FILE_ALIAS" ]] \
        || say "  PROBLEM: the environment's FT_HOST/FT_ALIAS_HOST differ from $SITE_ENV"
      a=$(IFS=,; printf '%s' "${SITE_NAMES[*]}")
      [[ $(site_env_value FT_HOSTS) == "$a" ]] || say "  PROBLEM: FT_HOSTS in $SITE_ENV is not '$a' (run the 'dirs' stage)"
      [[ $(site_env_value FT_PUBLIC_URL) == "https://$CANON_HOST" ]] \
        || say "  PROBLEM: FT_PUBLIC_URL in $SITE_ENV is not https://$CANON_HOST (run the 'dirs' stage)"
      say "  time zone: $(site_env_value TZ)"
    else
      say "  PROBLEM: no $SITE_ENV (docker compose needs it): run the 'dirs' stage"
    fi
  else
    say "  PROBLEM: no site name: run the 'dirs' stage with FT_HOST=<name>"
  fi

  step "Folders"
  for a in "$SRV_DIR" "$SRV_DIR/data" "$SRV_DIR/backups" "$ETC_DIR" "$ETC_DIR/www" "$LOG_DIR"; do show_path "$a"; done
  if [[ -d $LOG_DIR ]]; then
    if [[ -z $SB && $(stat -c '%u' -- "$LOG_DIR") != 0 ]]; then
      say "  PROBLEM: $LOG_DIR is not owned by root (run the 'dirs' stage: its owner could make root follow a link)"
    fi
    if [[ -n $(find "$LOG_DIR" -mindepth 1 \( ! -type f -o -links +1 \) -print 2>/dev/null | head -n 1) ]]; then
      say "  PROBLEM: $LOG_DIR holds something that is not a plain file (symbolic link, folder or hard link)"
    fi
  fi
  show_sync "$ERROR_PAGE" www/50x.html
  for a in "${LEGACY_GATE[@]}"; do
    if [[ -e $a || -L $a ]]; then
      say "  note: $a is left over from the old temporary password gate; nothing reads it (nginx-https removes it)"
    fi
  done
  while IFS= read -r a; do
    [[ -n $a ]] && say "  PROBLEM: $a matches the old vhost's include nginx-gate*.conf and would stop applying with the new vhost (nginx-https refuses until it is looked at)"
  done < <(stray_gate_includes)

  step "Proxy secret (values are never shown)"
  show_path "$SECRET_ENV"; show_path "$SECRET_INC"
  if [[ -f $SECRET_ENV && -f $SECRET_INC ]]; then
    a=$(sed -n 's/^FT_PROXY_SECRET=\([0-9a-f]\{64\}\)$/\1/p' "$SECRET_ENV" | head -n 1)
    b=$(sed -n 's/^proxy_set_header X-FT-Proxy-Secret "\([0-9a-f]\{64\}\)";$/\1/p' "$SECRET_INC" | head -n 1)
    if [[ -n $a && $a == "$b" ]]; then say "  the two files hold the same, well-formed secret"
    else say "  PROBLEM: the two files do not hold the same well-formed secret"; fi
    a=''; b=''
  fi

  step "nginx files"
  show_sync "$NGINX_DIR/conf.d/30-familytree.conf" nginx/conf.d/30-familytree.conf
  for s in acme tls headers proxy; do
    show_sync "$NGINX_DIR/snippets/familytree-$s.conf" "nginx/snippets/familytree-$s.conf"
  done
  if (( ! site )); then
    show_path "$VHOST"
  elif [[ -f $VHOST ]] && grep -q '^# familytree-variant: https' "$VHOST"; then
    show_sync "$VHOST" nginx/sites-available/familytree
  else
    show_sync "$VHOST" nginx/sites-available/familytree-http
  fi
  show_path "$VHOST_LINK"

  step "Certificate"
  if [[ -s $CERT_DIR/fullchain.pem ]]; then
    openssl x509 -in "$CERT_DIR/fullchain.pem" -noout -enddate -ext subjectAltName | sed 's/^/  /'
    if (( ! site )); then say "  (the site's names are not known: not compared)"
    elif cert_fresh; then say "  covers every name, more than 30 days left"
    else say "  PROBLEM: missing a name or 30 days or less left"; fi
  else
    say "  (none at $CERT_DIR)"
  fi

  step "nginx -t"
  nginx_test || say "  PROBLEM: nginx -t fails"
  if (( site )) && grep -Eq "conflicting server name \"($(names_re))\"" <<<"$NGINX_T_OUT"; then
    say "  PROBLEM: another vhost claims one of this site's names (see the warning above)"
  fi

  step "The other sites"
  show_path "$OTHERS_REQUIRED"
  if [[ -e $OTHERS_REQUIRED || -L $OTHERS_REQUIRED ]] && ! other_check_usable; then
    say "  PROBLEM: $OTHERS_REQUIRED is there, but no usable other-sites hook (${OTHER_CHECK:-check-other-sites.sh})"
  fi
  check_others_once || say "  PROBLEM: another site does not answer as recorded"

  if (( site )) && [[ -L $VHOST_LINK ]]; then
    verify_http || say "  PROBLEM: a :80 check failed"
    if grep -q '^# familytree-variant: https' "$VHOST" 2>/dev/null; then
      verify_https || say "  PROBLEM: a :443 check failed"
    fi
  fi

  step "App container, asked directly on $UPSTREAM without the secret header"
  code=$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://$UPSTREAM/" 2>/dev/null || true)
  case $code in
    403) say "  403: the app is up and refuses requests that did not come through nginx (as intended)" ;;
    000) say "  no answer: the container is not running or not published on $UPSTREAM" ;;
    *)   say "  PROBLEM: got $code; a request without the secret header must get 403" ;;
  esac

  step "Disk"
  df -h / | sed 's/^/  /'
}

# Writes only into an empty folder the caller names: no root, no lock, no
# nginx. Paths and the upstream are those the real stages would use (the
# FT_* settings and FT_SANDBOX apply as usual), the names come from FT_HOST /
# FT_ALIAS_HOST or site.env.
stage_render() { # <dir>
  local out=$1 f
  [[ -d $out && ! -L $out ]] || die "render: $out is not a folder"
  [[ -z $(ls -A -- "$out") ]] || die "render: $out is not empty"
  load_site || die "render: set FT_HOST (and optionally FT_ALIAS_HOST), or write $SITE_ENV with the 'dirs' stage"
  for f in conf.d/30-familytree.conf snippets/familytree-acme.conf snippets/familytree-tls.conf \
           snippets/familytree-headers.conf snippets/familytree-proxy.conf \
           sites-available/familytree sites-available/familytree-http; do
    mkdir -p -- "$out/${f%/*}"
    render "$SRC/nginx/$f" > "$out/$f"
    if grep -q '@@FT_' -- "$out/$f"; then die "internal: deploy/nginx/$f still has a @@FT_...@@ placeholder after rendering"; fi
    say "rendered $out/$f"
  done
  say "names: ${SITE_NAMES[*]} (from $SITE_FROM)"
}

# ---------------------------------------------------------------------------
main() {
  local stage=${1:-help}
  case $stage in
    help|-h|--help) usage; exit 0 ;;
    render)
      [[ $# -eq 2 ]] || die "usage: deploy/install.sh render <empty folder>"
      stage_render "$2"; exit 0 ;;
    gate|gate-remove)
      die "the '$stage' stage is gone (the site has its own sign-in). Gate files an older install left are removed by nginx-https and by disable." ;;
    dirs|secret|nginx-http|cert|nginx-https|status|disable) ;;
    *) usage >&2; die "unknown stage: $stage" ;;
  esac
  [[ $# -le 1 ]] || die "one stage at a time"
  begin "$stage"
  case $stage in
    dirs)        require_site dirs;        stage_dirs ;;
    secret)      load_site || true;        stage_secret ;;
    nginx-http)  require_site nginx-http;  stage_nginx_http ;;
    cert)        require_site cert;        stage_cert ;;
    nginx-https) require_site nginx-https; stage_nginx_https ;;
    status)      stage_status ;;
    disable)     stage_disable ;;
  esac
}

main "$@"

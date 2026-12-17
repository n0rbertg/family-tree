#!/usr/bin/env bash
# ============================================================================
# Unprivileged end-to-end test of deploy/nginx/*, deploy/www/50x.html and
# deploy/install.sh. Needs no root and touches nothing outside a throw-away
# folder: it builds a private nginx prefix that looks like a shared Debian
# nginx (http-level settings, default servers and one other site), starts that
# nginx and a stand-in for the app on loopback high ports, then runs every
# install.sh stage through FT_SANDBOX and checks the behaviour with curl:
# first with two names (the site and a forwarding English alias), then with
# one name only. Host names are RFC 2606 examples; nothing is resolved.
#
#   deploy/test/sandbox-test.sh            run everything, exit 0 only if all pass
#   KEEP=1 deploy/test/sandbox-test.sh     leave the folder and processes for a look
#   V=1 ...                                also print the installer's output
#
# Ports (override if taken): FT_TEST_HTTP=18080 FT_TEST_HTTPS=18443 FT_TEST_APP=18787
# ============================================================================
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(dirname -- "$HERE")
I=$DEPLOY/install.sh
HTTP=${FT_TEST_HTTP:-18080}; HTTPS=${FT_TEST_HTTPS:-18443}; APP=${FT_TEST_APP:-18787}
BASE=$(mktemp -d "${TMPDIR:-/tmp}/familytree-deploytest.XXXXXX")
SB=$BASE/sb
PASS=0; FAIL=0; STUB_PID=''

cleanup() {
  if [[ ${KEEP:-0} == 1 ]]; then
    echo "KEEP=1: left $BASE (nginx pid $(cat "$SB/run/nginx.pid" 2>/dev/null), stub pid $STUB_PID)"; return
  fi
  [[ -s $SB/run/nginx.pid ]] && kill "$(cat "$SB/run/nginx.pid")" 2>/dev/null
  [[ -n $STUB_PID ]] && kill "$STUB_PID" 2>/dev/null
  rm -rf -- "$BASE"
}
trap cleanup EXIT

ok()   { PASS=$((PASS+1)); printf 'PASS  %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf 'FAIL  %s\n        want: %s\n        got:  %s\n' "$1" "$2" "$3"; }
eq()   { if [[ $2 == "$3" ]]; then ok "$1"; else bad "$1" "$2" "$3"; fi; }      # name want got
has()  { if [[ $3 == *"$2"* ]]; then ok "$1"; else bad "$1" "contains: $2" "$3"; fi; }
hasnt(){ if [[ $3 != *"$2"* ]]; then ok "$1"; else bad "$1" "does not contain: $2" "(it does)"; fi; }
sect() { printf '\n--- %s\n' "$1"; }
kind() { if [[ -L $1 ]]; then echo link; elif [[ -f $1 ]]; then echo "$(stat -c %a "$1") file"; else echo other; fi; }

for p in "$HTTP" "$HTTPS" "$APP"; do
  if ss -ltn 2>/dev/null | grep -q ":$p\b"; then echo "port $p is in use; set FT_TEST_HTTP/HTTPS/APP"; exit 2; fi
done

# ---- the throw-away prefix ---------------------------------------------------
mkdir -p "$SB"/{run,srv,tmp,etc/nginx/{conf.d,sites-available,sites-enabled,snippets},var/log/nginx,var/www}
touch "$SB/.familytree-sandbox"
cp /etc/nginx/mime.types "$SB/etc/nginx/mime.types"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3 -subj "/CN=other.example.net" \
  -keyout "$SB/etc/nginx/other.key" -out "$SB/etc/nginx/other.crt" 2>/dev/null
cat > "$SB/etc/nginx/nginx.conf" <<CONF
# Stand-in for /etc/nginx/nginx.conf: the http-level settings of a Debian/Ubuntu
# nginx that already serves other sites (TLS 1.0-1.3 allowed at http level).
pid $SB/run/nginx.pid;
error_log $SB/var/log/nginx/error.log;
events { worker_connections 768; }
http {
	sendfile on;
	tcp_nopush on;
	types_hash_max_size 2048;
	server_tokens off;
	include $SB/etc/nginx/mime.types;
	default_type application/octet-stream;
	ssl_protocols TLSv1 TLSv1.1 TLSv1.2 TLSv1.3;
	ssl_prefer_server_ciphers on;
	access_log $SB/var/log/nginx/access.log;
	gzip on;
	client_body_temp_path $SB/tmp/body;
	proxy_temp_path $SB/tmp/proxy;
	fastcgi_temp_path $SB/tmp/fastcgi;
	uwsgi_temp_path $SB/tmp/uwsgi;
	scgi_temp_path $SB/tmp/scgi;
	include $SB/etc/nginx/conf.d/*.conf;
	include $SB/etc/nginx/sites-enabled/*;
}
CONF
# Stand-ins for other sites' files on the same nginx.
# (An http-level limit_req_status of another site, as ours must not rely on it.)
cat > "$SB/etc/nginx/conf.d/10-other-site-limits.conf" <<'CONF'
map $request_method:$uri $other_login_key { default ""; "~^POST:/login(?:/|$)" $binary_remote_addr; }
limit_req_zone $other_login_key zone=other_login:10m rate=6r/m;
limit_req_status 429;
CONF
cat > "$SB/etc/nginx/snippets/tls-params.conf" <<'CONF'
ssl_protocols TLSv1.2 TLSv1.3;
ssl_session_cache shared:SSL:10m;
ssl_session_tickets off;
CONF
echo "server { listen 127.0.0.1:$HTTP default_server; listen [::1]:$HTTP default_server; return 444; }" \
  > "$SB/etc/nginx/sites-available/000-default-deny"
# The default :443 server decides the protocol versions for every name on the
# socket (it inherits TLS 1.0-1.3 from the http level). Its
# cipher list is opened completely here, so that when a TLS 1.0/1.1 handshake
# to OUR names is refused below, it is our snippet's cipher list that refused
# it and not a default of this machine's OpenSSL.
echo "server { listen 127.0.0.1:$HTTPS ssl http2 default_server; listen [::1]:$HTTPS ssl http2 default_server; ssl_reject_handshake on; ssl_ciphers ALL:@SECLEVEL=0; }" \
  > "$SB/etc/nginx/sites-available/000-default-tls"
cat > "$SB/etc/nginx/sites-available/other-site" <<CONF
server {
    listen 127.0.0.1:$HTTPS ssl http2;
    server_name other.example.net;
    ssl_certificate $SB/etc/nginx/other.crt;
    ssl_certificate_key $SB/etc/nginx/other.key;
    include snippets/tls-params.conf;
    location / { return 200 "other site\n"; }
}
CONF
for s in 000-default-deny 000-default-tls other-site; do ln -s "../sites-available/$s" "$SB/etc/nginx/sites-enabled/$s"; done

NGX=(nginx -c "$SB/etc/nginx/nginx.conf" -p "$SB/" -e "$SB/var/log/nginx/error.log")
"${NGX[@]}" || { echo "could not start the sandbox nginx"; exit 2; }
sleep 0.5

# The site's names in this test (RFC 2606 examples).
C=csaladfa.example.org     # the site
A=family.example.org       # the optional English alias that forwards to it

export FT_SANDBOX=$SB FT_UPSTREAM=127.0.0.1:$APP FT_SANDBOX_HTTP_PORT=$HTTP FT_SANDBOX_HTTPS_PORT=$HTTPS
unset FT_HOST FT_ALIAS_HOST FT_TZ FT_OTHER_SITES_CHECK FT_SANDBOX_SRC
run() { # <name> <want-rc> <stage> : runs the installer, keeps its output in $OUT
  local name=$1 want=$2; shift 2
  OUT=$("$I" "$@" 2>&1); RC=$?
  [[ ${V:-0} == 1 ]] && printf '%s\n' "$OUT" | sed "s|$SB|<SB>|g; s/^/      | /"
  eq "$name (exit $want)" "$want" "$RC"
}
snap() { ( cd "$SB" && find etc/nginx etc/familytree \( -type f -o -type l \) ! -name '*.key' 2>/dev/null | sort | while read -r f; do
           if [[ -L $f ]]; then echo "L $(readlink "$f") $f"; else echo "$(sha256sum < "$f") $(stat -c %a "$f") $f"; fi; done ); }
start_stub() {
  [[ -n $STUB_PID ]] && kill "$STUB_PID" 2>/dev/null && sleep 0.3
  python3 -I "$HERE/stub-app.py" "$APP" "$SB/etc/familytree/proxy.env" >/dev/null 2>&1 &
  STUB_PID=$!; sleep 0.7
}
CA=$SB/etc/letsencrypt/live/familytree/fullchain.pem
RES=(--resolve "$A:$HTTPS:127.0.0.1" --resolve "$C:$HTTPS:127.0.0.1"
     --resolve "$A:$HTTP:127.0.0.1"  --resolve "$C:$HTTP:127.0.0.1")
c()  { curl -s -m 30 --cacert "$CA" "${RES[@]}" "$@"; }
F=https://$A:$HTTPS; S=https://$C:$HTTPS
VH=$SB/etc/nginx/sites-available/familytree
strip() { grep -v -E '^[[:space:]]*(#|$)' "$@"; }   # a config file without comments and blank lines
last_server() { strip "$1" | tac | sed -n '1,/^server {/p' | tac; }   # the site's :443 server block

# ---- stages, in the order a new host runs them ------------------------------------
sect "install.sh stages (two names: $C and the alias $A)"
before=$(snap); run "dirs without FT_HOST and without site.env -> refused" 1 dirs
has "  says what to do"                 "FT_HOST is not set and $SB/etc/familytree/site.env does not exist" "$OUT"
has "  with an example"                 "FT_HOST=csaladfa.example.org" "$OUT"
has "  the example sets the time zone"  "FT_TZ=Europe/Budapest deploy/install.sh dirs" "$OUT"
eq  "  nothing changed"                 "$before" "$(snap)"
FT_HOST='bad_name.example.org' run "dirs with a malformed FT_HOST -> refused" 1 dirs
has "  says why"                        "is not a plain host name" "$OUT"
FT_ALIAS_HOST=$A run "FT_ALIAS_HOST without FT_HOST -> refused" 1 dirs
FT_HOST=$C FT_ALIAS_HOST=$C run "alias equal to the site's name -> refused" 1 dirs
FT_HOST=$C FT_ALIAS_HOST=$A FT_TZ='Europe/Budapest; rm' run "a malformed FT_TZ -> refused" 1 dirs
# The first site.env decides the app's time zone: without FT_TZ it is a guess,
# and the installer must say so loudly (an older install may have run with
# another zone).
echo 'Etc/UTC' > "$SB/etc/timezone"
FT_HOST=$C FT_ALIAS_HOST=$A run "first dirs without FT_TZ" 0 dirs
has "  says where the time zone came from" "time zone: Etc/UTC (from this machine's /etc/timezone)" "$OUT"
has "  loudly, since it is a guess"     "## The app's time zone is Etc/UTC, taken from this machine's /etc/timezone: FT_TZ was not set." "$OUT"
has "  site.env has it"                 "TZ=Etc/UTC" "$(cat "$SB/etc/familytree/site.env")"
rm -f "$SB/etc/timezone" "$SB/etc/familytree/site.env"
FT_HOST=$C FT_ALIAS_HOST=$A run "first dirs without FT_TZ, no /etc/timezone" 0 dirs
has "  UTC, said loudly"                "## The app's time zone is UTC, taken from the default: FT_TZ was not set." "$OUT"
rm -f "$SB/etc/familytree/site.env"
FT_HOST=$C FT_ALIAS_HOST=$A FT_TZ=Europe/Budapest run "dirs" 0 dirs
has "  says where the time zone came from" "time zone: Europe/Budapest (from FT_TZ)" "$OUT"
hasnt "  no loud time zone warning with FT_TZ" "FT_TZ was not set" "$OUT"
eq "  /srv/familytree is 0700"          700 "$(stat -c %a "$SB/srv/familytree")"
eq "  data/ is 0700"                    700 "$(stat -c %a "$SB/srv/familytree/data")"
eq "  backups/ is 0700"                 700 "$(stat -c %a "$SB/srv/familytree/backups")"
eq "  /etc/familytree is 0711"          711 "$(stat -c %a "$SB/etc/familytree")"
eq "  nginx log folder is 0710"         710 "$(stat -c %a "$SB/var/log/nginx/familytree")"
eq "  access.log is a 0640 regular file" "640 file" "$(kind "$SB/var/log/nginx/familytree/access.log")"
eq "  error.log is a 0640 regular file"  "640 file" "$(kind "$SB/var/log/nginx/familytree/error.log")"
eq "  no temporary file left in the log folder" 2 "$(ls -A "$SB/var/log/nginx/familytree" | wc -l)"
eq "  50x.html installed unchanged"     0   "$(cmp -s "$DEPLOY/www/50x.html" "$SB/etc/familytree/www/50x.html"; echo $?)"
eq "  site.env is 0644"                 644 "$(stat -c %a "$SB/etc/familytree/site.env")"
eq "  site.env holds the settings" \
   "FT_HOST=$C|FT_ALIAS_HOST=$A|FT_HOSTS=$C,$A|FT_PUBLIC_URL=https://$C|TZ=Europe/Budapest" \
   "$(grep -v '^#' "$SB/etc/familytree/site.env" | paste -sd'|' -)"
has "  site.env carries the marker"     "familytree-managed" "$(head -n 1 "$SB/etc/familytree/site.env")"
before=$(snap); run "dirs again, names now from site.env" 0 dirs
eq "  second run changed nothing"       "$before" "$(snap)"
has "  it names the site"               "site:    $C $A" "$OUT"
has "  time zone kept from site.env"    "time zone: Europe/Budapest (from $SB/etc/familytree/site.env)" "$OUT"
hasnt "  no loud time zone warning (site.env existed)" "FT_TZ was not set" "$OUT"
eq "  no other-sites hook: no other-sites-required file" absent \
   "$([[ -e $SB/etc/familytree/other-sites-required ]] && echo there || echo absent)"
run "secret" 0 secret
SECRET=$(sed -n 's/^FT_PROXY_SECRET=//p' "$SB/etc/familytree/proxy.env")
eq "  secret is 64 hex characters"      64  "${#SECRET}"
hasnt "  secret is not in the installer's output" "$SECRET" "$OUT"
eq "  proxy.env is 0600"                600 "$(stat -c %a "$SB/etc/familytree/proxy.env")"
eq "  nginx-proxy-secret.conf is 0600"  600 "$(stat -c %a "$SB/etc/familytree/nginx-proxy-secret.conf")"
before=$(snap); run "secret again" 0 secret
eq "  second run changed nothing"       "$before" "$(snap)"
start_stub
FT_HOST=other.example.net run "nginx-http with an FT_HOST that differs from site.env -> refused" 1 nginx-http
has "  says how to change the names"    "run the 'dirs' stage with the new values first" "$OUT"
run "gate (a stage that no longer exists)" 1 gate
has "  says why"                        "the site has its own sign-in" "$OUT"
run "nginx-http" 0 nginx-http
has "  ACME probe served on :80"        "acme-challenge/<probe>      200, token served" "$OUT"
eq "  no other-sites hook in a sandbox: said once" 1 "$(grep -c '^other sites: not checked' <<<"$OUT")"
eq "  nginx -t on the http-only variant" 0  "$("${NGX[@]}" -t >/dev/null 2>&1; echo $?)"
eq "  :80 server_name carries both names" "server_name $C $A;" "$(grep -o 'server_name .*;' "$VH")"
run "cert (sandbox: self-signed stand-in)" 0 cert
has "  certbot command line shown"      "certbot certonly --webroot -w $SB/var/www/letsencrypt --cert-name familytree -d $C -d $A --non-interactive" "$OUT"
run "nginx-https" 0 nginx-https
has "  installer's own :443 checks passed" "TLS 1.1 handshake to $C refused" "$OUT"
has "  installer checked TLS 1.0"       "TLS 1.0 handshake to $C refused" "$OUT"
has "  installer checked our cipher list" "TLS 1.2 with only CBC cipher suites refused by $C" "$OUT"
has "  installer checked the alias"     "ok    https://$A/some/page?x=1   302 https://$C/some/page?x=1&lang=en" "$OUT"
eq "  nginx -t on the full vhost"       0   "$("${NGX[@]}" -t >/dev/null 2>&1; echo $?)"
before=$(snap); run "nginx-https again" 0 nginx-https
has "  second run did not reload nginx" "nothing changed; nginx was not reloaded" "$OUT"
eq "  second run changed nothing"       "$before" "$(snap)"
run "nginx-http after https leaves the https vhost alone" 0 nginx-http
eq "  still the https vhost"            "$before" "$(snap)"

# ---- templates -------------------------------------------------------------------
sect "templates: what install.sh renders"
eq  "no placeholder left in any installed file" "" \
    "$(grep -rl '@@' "$SB/etc/nginx/conf.d/30-familytree.conf" "$SB"/etc/nginx/snippets/familytree-*.conf "$VH")"
eq  "three servers: :80, the alias, the site" 3 "$(grep -c '^server {' "$VH")"
eq  "the alias forwards to the site"    "return 302 https://$C\$ft_en_uri;" "$(grep -o 'return 302 .*;' "$VH")"
hasnt "no gate include any more"        "nginx-gate" "$(cat "$VH")"
mkdir "$BASE/r1"
run "render (names from site.env, no root, sandbox paths)" 0 render "$BASE/r1"
eq  "  rendered vhost = installed vhost" 0 "$(cmp -s "$BASE/r1/sites-available/familytree" "$VH"; echo $?)"
eq  "  rendered conf.d = installed conf.d" 0 "$(cmp -s "$BASE/r1/conf.d/30-familytree.conf" "$SB/etc/nginx/conf.d/30-familytree.conf"; echo $?)"
run "render into a folder that is not empty -> refused" 1 render "$BASE/r1"
mkdir "$BASE/r2"
FT_HOST=$C run "render with one name" 0 render "$BASE/r2"
eq  "  two servers: :80 and the site"   2 "$(grep -c '^server {' "$BASE/r2/sites-available/familytree")"
hasnt "  no forwarding server"          "return 302" "$(cat "$BASE/r2/sites-available/familytree")"
eq  "  :80 server_name is the site alone" "server_name $C;" "$(grep -m1 -o 'server_name .*;' "$BASE/r2/sites-available/familytree")"
eq  "  the only difference to two names is the alias server and the :80 name" \
    "$(strip "$BASE/r1/sites-available/familytree" | grep -v -e "server_name $C $A;" | sed -n '1,/^}/p')" \
    "$(strip "$BASE/r2/sites-available/familytree" | grep -v -e "server_name $C;" | sed -n '1,/^}/p')"
eq  "  the site's :443 server is the same either way" \
    "$(last_server "$BASE/r1/sites-available/familytree")" \
    "$(last_server "$BASE/r2/sites-available/familytree")"

# ---- :80 ---------------------------------------------------------------------
sect ":80 server"
echo tok > "$SB/var/www/letsencrypt/.well-known/acme-challenge/tok123"; chmod 644 "$SB/var/www/letsencrypt/.well-known/acme-challenge/tok123"
for h in "$C" "$A"; do
  eq "$h ACME token"         $'tok\n200' "$(c -w '%{http_code}' "http://$h:$HTTP/.well-known/acme-challenge/tok123")"
  eq "$h ACME unknown token" 404        "$(c -o /dev/null -w '%{http_code}' "http://$h:$HTTP/.well-known/acme-challenge/nope")"
  eq "$h http -> https"      "301 https://$h/a/b?c=d" "$(c -o /dev/null -w '%{http_code} %{redirect_url}' "http://$h:$HTTP/a/b?c=d")"
done
eq "unknown host on :80 still gets the default server (444: empty reply)" 52 \
   "$(curl -s -o /dev/null -m 5 --resolve "unknown.example.org:$HTTP:127.0.0.1" "http://unknown.example.org:$HTTP/"; echo $?)"

# ---- alias redirect ----------------------------------------------------------
sect "$A :443 -> $C, same path and query, lang=en"
redir() { eq "redirect $1" "302 https://$C$2" "$(c -o /dev/null -w '%{http_code} %{redirect_url}' "$F$1")"; }
redir '/'                                 '/?lang=en'
redir '/join'                             '/join?lang=en'
redir '/person/I12?tab=photos'            '/person/I12?tab=photos&lang=en'
redir '/a%20b/%C3%A1rv%C3%ADz?q=%26x&y=2' '/a%20b/%C3%A1rv%C3%ADz?q=%26x&y=2&lang=en'
redir '/p?'                               '/p?lang=en'
redir '/p?lang=hu'                        '/p?lang=hu'
redir '/p?a=1&lang=hu&b=2'                '/p?a=1&lang=hu&b=2'
redir '/p?language=x'                     '/p?language=x&lang=en'
redir '/x%0d%0aSet-Cookie:a=b'            '/x%0d%0aSet-Cookie:a=b?lang=en'
H=$(c -o /dev/null -D - "$F/join" | tr -d '\r')
has "redirect carries HSTS without includeSubDomains" $'strict-transport-security: max-age=31536000\n' "$H"$'\n'
hasnt "redirect sets no cookie from the path"         "set-cookie" "$H"
eq "the site needs no password at nginx"  200 "$(c -o /dev/null -w '%{http_code}' "$S/")"

# ---- what the app receives ------------------------------------------------------------
sect "proxy headers (the client tries to forge each of them)"
J=$(c -H 'X-Real-IP: 6.6.6.6' -H 'X-Forwarded-For: 6.6.6.6, 7.7.7.7' -H 'X-Forwarded-Proto: http' \
      -H 'X-Forwarded-Host: evil.example.org' -H 'Forwarded: for=6.6.6.6' -H 'X-FT-Proxy-Secret: guess' \
      -H 'Authorization: Basic eDp5' -H 'Cookie: s=1' "$S/api/tree?x=1")
has "Host is the public name"              "\"Host\": \"$C\""                "$J"
has "X-Real-IP is the peer address"        '"X-Real-IP": "127.0.0.1"'        "$J"
has "X-Forwarded-For is the peer address"  '"X-Forwarded-For": "127.0.0.1"'  "$J"
has "X-Forwarded-Proto is https"           '"X-Forwarded-Proto": "https"'    "$J"
has "X-Forwarded-Host removed"             '"X-Forwarded-Host": null'        "$J"
has "Forwarded removed"                    '"Forwarded": null'               "$J"
has "Authorization not passed to the app"  '"Authorization": null'           "$J"
has "cookies passed through"               '"Cookie": "s=1"'                 "$J"
has "secret header replaced by nginx's"    '"secret": "matches proxy.env, sent once"' "$J"
for p in / /assets/app.js /api/tree /api/join /api/join/check /api/media/upload /api/admin/import \
         /api/admin/export /api/admin/export/zip /api/media/abc123 /healthz; do
  eq "secret header present on $p" 200 "$(c -o /dev/null -w '%{http_code}' -X POST -d x "$S$p")"
done
eq "direct request to the app port, no secret -> 403" 403 "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$APP/api/tree")"
sleep 8   # let the join bucket drain before the rate-limit test below

# ---- body limits -------------------------------------------------------------------
sect "request body limits"
mk() { head -c "$1" /dev/zero > "$BASE/body"; }
post() { c -o /dev/null -w '%{http_code}' -X POST -H 'Expect:' -H 'Content-Type: application/octet-stream' --data-binary @"$BASE/body" "$S$1"; }
mk 900000;   eq "0.9 MB to /api/people -> passes"        200 "$(post /api/people)"
mk 2000000;  eq "2 MB to /api/people -> 413"             413 "$(post /api/people)"
             eq "2 MB to /api/media/abc -> 413"          413 "$(post /api/media/abc)"
             eq "2 MB to /api/admin/export -> 413"       413 "$(post /api/admin/export)"
             eq "2 MB to /api/media/upload -> passes"    200 "$(post /api/media/upload)"
mk 31000000; eq "31 MB to /api/media/upload -> passes"   200 "$(post /api/media/upload)"
             eq "31 MB to /api/admin/import -> passes"   200 "$(post /api/admin/import)"
mk 34000000; eq "34 MB to /api/media/upload -> 413"      413 "$(post /api/media/upload)"
             eq "34 MB to /api/admin/import -> 413"      413 "$(post /api/admin/import)"
mk 300000
codes=$( for i in 1 2 3 4 5 6; do ( c -o /dev/null -w '%{http_code}\n' --limit-rate 100k -X POST -H 'Expect:' --data-binary @"$BASE/body" "$S/api/media/upload" ) & sleep 0.15; done; wait )
eq "6 slow uploads at once from one address: 4 accepted, 2 get 429" "4x200 2x429" \
   "$(grep -c 200 <<<"$codes")x200 $(grep -c 429 <<<"$codes")x429"
rm -f "$BASE/body"

# ---- join rate limit ---------------------------------------------------------------
sect "join rate limit (30 r/m, burst 20, nodelay)"
codes=''; for i in $(seq 1 30); do codes+="$(c -o /dev/null -w '%{http_code}' -X POST -d '{}' "$S/api/join") "; done
eq "30 rapid POSTs to /api/join: 21 pass, 9 get 429" "21x200 9x429" \
   "$(grep -o 200 <<<"$codes" | wc -l)x200 $(grep -o 429 <<<"$codes" | wc -l)x429"
eq "other routes are not limited meanwhile" 200 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"
eq "the /join page is not limited"          200 "$(c -o /dev/null -w '%{http_code}' "$S/join")"

# ---- responses nginx makes itself ----------------------------------------------------
sect "error page, pass-through, compression, log"
has "app's own 503 passes through untouched" "unavailable 503" "$(c -w ' %{http_code}' "$S/app503")"
H=$(c -H 'Accept-Encoding: gzip' -o /dev/null -D - "$S/api/tree?pad=$(head -c 1500 /dev/zero | tr '\0' a)" | tr -d '\r')
has "JSON is gzip-compressed by nginx"       "content-encoding: gzip" "$H"
c -o /dev/null -e "https://$C/search?name=Kovacs" "$S/api/people?name=Kov%C3%A1cs+J%C3%A1nos"
L=$(tail -n 1 "$SB/var/log/nginx/familytree/access.log")
has   "access log has the path"              '"GET /api/people HTTP/2.0" 200' "$L"
hasnt "access log has no query string"       'Kov' "$L"
kill "$STUB_PID"; STUB_PID=''; sleep 0.4
H=$(c -o "$BASE/502.html" -D - "$S/person/I1" | tr -d '\r')
has "app down -> 502"                        "HTTP/2 502" "$H"
eq  "  body is deploy/www/50x.html"          0 "$(cmp -s "$BASE/502.html" "$DEPLOY/www/50x.html"; echo $?)"
has "  served as UTF-8 HTML"                 "content-type: text/html; charset=utf-8" "$H"
has "  HSTS"                                 "strict-transport-security: max-age=31536000" "$H"
has "  no-store"                             "cache-control: no-store" "$H"
has "  CSP without script"                   "content-security-policy: default-src 'none'; style-src 'unsafe-inline'" "$H"
eq  "app down, API POST -> 502"              502 "$(c -o /dev/null -w '%{http_code}' -X POST -d '{}' "$S/api/people")"
eq  "error page is not addressable directly" 404 "$(c -o /dev/null -w '%{http_code}' "$S/ft-unavailable.html")"
start_stub

# ---- TLS -----------------------------------------------------------------------------
sect "TLS"
tls() { timeout 10 openssl s_client -connect "127.0.0.1:$HTTPS" -servername "$1" "${@:2}" </dev/null >/dev/null 2>&1; echo $?; }
# Protocol versions on a shared :443 belong to the default server (which here
# allows TLS 1.0-1.3 and, in this test, every cipher). What keeps old TLS
# away from our names is the AEAD-only ssl_ciphers of
# snippets/familytree-tls.conf, so that list is tested by itself too.
CBC='ECDHE-ECDSA-AES256-SHA384:ECDHE-ECDSA-AES128-SHA256:ECDHE-ECDSA-AES256-SHA:ECDHE-ECDSA-AES128-SHA:@SECLEVEL=0'
for h in "$C" "$A"; do
  eq "$h: TLS 1.0 refused"  1 "$(tls "$h" -tls1   -cipher ALL:@SECLEVEL=0)"
  eq "$h: TLS 1.1 refused"  1 "$(tls "$h" -tls1_1 -cipher ALL:@SECLEVEL=0)"
  eq "$h: TLS 1.2 with only CBC cipher suites refused" 1 "$(tls "$h" -tls1_2 -cipher "$CBC")"
  eq "$h: TLS 1.2 accepted" 0 "$(tls "$h" -tls1_2)"
  eq "$h: TLS 1.3 accepted" 0 "$(tls "$h" -tls1_3)"
done
eq "the same CBC-only client IS accepted by a server without our cipher list (the check has teeth)" 0 \
   "$(tls other.example.net -tls1_2 -cipher "$CBC")"
eq "no TLS session tickets on TLS 1.2" 0 \
   "$(timeout 10 openssl s_client -connect "127.0.0.1:$HTTPS" -servername "$C" -tls1_2 </dev/null 2>/dev/null | grep -c 'TLS session ticket:')"
eq "the other site's vhost still answers" "other site" "$(curl -s --cacert "$SB/etc/nginx/other.crt" --resolve "other.example.net:$HTTPS:127.0.0.1" "https://other.example.net:$HTTPS/")"

# ---- requests nginx answers by itself ---------------------------------------------------
# The app (net/http) answers an oversized or malformed request with a bare
# 431/400 that carries none of its security headers; nothing in net/http can
# change that. It is harmless only as long as such a request never gets as far
# as the app, so that is what is proven here: nginx refuses each of them
# itself. Its built-in error page is recognisable (<center>nginx</center>);
# the stand-in app would have answered 200 with JSON.
sect "oversized and malformed requests stop at nginx"
BIG=$(head -c 40000 /dev/zero | tr '\0' a)
R=$(c --http1.1 -w '\n%{http_code}' -H "X-Big: $BIG" "$S/api/tree")
eq  "HTTP/1.1, one 40 kB header -> 400 from nginx"  400 "${R##*$'\n'}"
has "  nginx's own error page"                     "<center>nginx</center>" "$R"
R=$(c --http2 -o /dev/null -w '%{http_code}' -H "X-Big: $BIG" "$S/api/tree"; echo " rc=$?")
[[ $R != 200* ]] && ok "HTTP/2, one 40 kB header -> not passed on ($R)" || bad "HTTP/2, one 40 kB header" "anything but 200" "$R"
R=$(c --http1.1 -w '\n%{http_code}' -H "X-A: ${BIG:0:7000}" -H "X-B: ${BIG:0:7000}" -H "X-C: ${BIG:0:7000}" -H "X-D: ${BIG:0:7000}" -H "X-E: ${BIG:0:7000}" "$S/api/tree")
eq  "HTTP/1.1, five 7 kB headers (over 4 x 8 kB in all) -> 400 from nginx" 400 "${R##*$'\n'}"
has "  nginx's own error page"                     "<center>nginx</center>" "$R"
eq  "three 7 kB headers are within nginx's limit and reach the app" 200 \
    "$(c --http1.1 -o /dev/null -w '%{http_code}' -H "X-A: ${BIG:0:7000}" -H "X-B: ${BIG:0:7000}" -H "X-C: ${BIG:0:7000}" "$S/api/tree")"
raw() { # <request bytes> -> the response, over TLS as HTTP/1.1
  printf '%b' "$1" | timeout 10 openssl s_client -quiet -connect "127.0.0.1:$HTTPS" -servername "$C" -alpn http/1.1 2>/dev/null
}
R=$(raw "GET /api/tree HTTP/1.1\r\nHost: $C\r\nConnection: close\r\n\r\n")
has "a well-formed raw request passes (the raw client works)" "HTTP/1.1 200" "$R"
R=$(raw "GET /api/tree HTTP/1.1\r\nHost: $C\r\nBad Header\r\nConnection: close\r\n\r\n")
has "malformed header line -> 400"               "HTTP/1.1 400" "$R"
has "  nginx's own error page"                   "<center>nginx</center>" "$R"
R=$(raw "GET /api/tree HTTP/1.1\r\nHost: $C\r\nHost: $C\r\nConnection: close\r\n\r\n")
has "two Host headers -> 400"                    "HTTP/1.1 400" "$R"
has "  nginx's own error page"                   "<center>nginx</center>" "$R"
R=$(raw "GET /api/tree HTTP/1.1\r\nConnection: close\r\n\r\n")
has "no Host header -> 400"                      "HTTP/1.1 400" "$R"
has "  nginx's own error page"                   "<center>nginx</center>" "$R"
R=$(raw "GET /${BIG:0:9000} HTTP/1.1\r\nHost: $C\r\nConnection: close\r\n\r\n")
has "9 kB request line -> 414"                   "HTTP/1.1 414" "$R"
has "  nginx's own error page"                   "<center>nginx</center>" "$R"

# ---- the log folder ---------------------------------------------------------------------
# Root creates and chowns the log files by name (the installer, nginx's master
# on every reopen, logrotate). If the folder ever holds a symbolic link, that
# becomes "create a file anywhere and hand it to the nginx user".
sect "log folder: nothing but plain files, and nothing is followed"
LOGD=$SB/var/log/nginx/familytree
mv "$LOGD/access.log" "$BASE/access.log.keep"   # nginx keeps writing to it; put back below
ln -s "$BASE/victim-file" "$LOGD/access.log"
run "dirs with a dangling symbolic link named access.log -> refused" 1 dirs
has "  says what it found"                "is not a plain file" "$OUT"
has "  names the link"                    "$LOGD/access.log" "$OUT"
eq  "  nothing was created through the link" absent "$([[ -e $BASE/victim-file ]] && echo created || echo absent)"
eq  "  the link was not touched"          "$BASE/victim-file" "$(readlink "$LOGD/access.log")"
rm "$LOGD/access.log"
run "dirs with access.log missing -> created" 0 dirs
has "  reported"                          "created  $LOGD/access.log" "$OUT"
eq  "  0640 regular file"                 "640 file" "$(kind "$LOGD/access.log")"
eq  "  single name (no stray hard link)"  1 "$(stat -c %h "$LOGD/access.log")"
eq  "  no temporary file left behind"     0 "$(ls -A "$LOGD" | grep -c familytree-new)"
mv -f "$BASE/access.log.keep" "$LOGD/access.log"
ln "$LOGD/error.log" "$LOGD/second-name.log"
run "dirs with a hard-linked file in the log folder -> refused" 1 dirs
rm "$LOGD/second-name.log"
mkdir "$LOGD/sub"
run "dirs with a folder in the log folder -> refused" 1 dirs
rmdir "$LOGD/sub"
chmod 0644 "$LOGD/error.log"
run "dirs with a world-readable log file -> mode repaired" 0 dirs
eq  "  error.log is 0640 again"           640 "$(stat -c %a "$LOGD/error.log")"

# ---- the installer refuses and rolls back ----------------------------------------------
sect "install.sh safety"
SRC2=$BASE/src2
# A copy of deploy/ for tests with altered files. The repository's own
# other-sites hook (if any) is never part of it: in a FT_SANDBOX_SRC tree,
# check-other-sites.sh is the default hook, so each test puts its own there.
fresh_src() { rm -rf "$SRC2"; cp -a "$DEPLOY" "$SRC2"; rm -f "$SRC2/check-other-sites.sh"; }

cp -a "$SB/etc/nginx/conf.d/30-familytree.conf" "$BASE/keep.conf"
printf '# somebody else wrote this\nmap $host $other { default 1; }\n' > "$SB/etc/nginx/conf.d/30-familytree.conf"
before=$(snap); run "a file without our marker sits in our place -> refused" 1 nginx-https
has "  says why"            "has no 'familytree-managed' line" "$OUT"
eq  "  nothing changed"     "$before" "$(snap)"
cp -a "$BASE/keep.conf" "$SB/etc/nginx/conf.d/30-familytree.conf"

rm "$SB/etc/nginx/sites-enabled/familytree"; ln -s ../sites-available/other-site "$SB/etc/nginx/sites-enabled/familytree"
before=$(snap); run "sites-enabled/familytree is somebody else's link -> refused" 1 nginx-https
eq  "  nothing changed"     "$before" "$(snap)"
rm "$SB/etc/nginx/sites-enabled/familytree"; ln -s ../sites-available/familytree "$SB/etc/nginx/sites-enabled/familytree"

printf 'map $host $ft_en_uri { default x; }\n' > "$SB/etc/nginx/conf.d/99-someone.conf"
run "another site's file already uses an ft_* name -> refused" 1 nginx-https
has "  names the file"      "99-someone.conf" "$OUT"
rm "$SB/etc/nginx/conf.d/99-someone.conf"

fresh_src; echo '# edit' >> "$SRC2/nginx/snippets/familytree-headers.conf"
before=$(snap); FT_SANDBOX_SRC=$SRC2 FT_OTHER_SITES_CHECK=/bin/false run "other sites unhealthy BEFORE the change -> refused" 1 nginx-https
has "  says nothing was changed" "BEFORE any change by this script. Nothing was changed." "$OUT"
eq  "  nothing changed"     "$before" "$(snap)"

fresh_src; echo '# edit' >> "$SRC2/nginx/conf.d/30-familytree.conf"
sed -i 's/client_max_body_size 1m;/client_max_body_size 1m;\n    no_such_directive on;/' "$SRC2/nginx/sites-available/familytree"
before=$(snap); FT_SANDBOX_SRC=$SRC2 run "new files fail nginx -t -> rolled back" 1 nginx-https
has "  nginx -t error shown"     'unknown directive "no_such_directive"' "$OUT"
hasnt "  nginx was not reloaded" "reloaded sandbox nginx" "$OUT"
eq  "  files byte-identical to before" "$before" "$(snap)"

fresh_src; sed -i 's/@@FT_HOST@@;/@@FT_HOTS@@;/' "$SRC2/nginx/sites-available/familytree"
before=$(snap); FT_SANDBOX_SRC=$SRC2 run "a misspelt placeholder in a template -> refused" 1 nginx-https
has "  says so"                  "still has a @@FT_...@@ placeholder" "$OUT"
eq  "  files byte-identical to before" "$before" "$(snap)"

cat > "$SB/etc/nginx/sites-available/squatter" <<CONF
server { listen 127.0.0.1:$HTTP; server_name $C; return 200 "somebody else\n"; }
CONF
ln -s ../sites-available/squatter "$SB/etc/nginx/sites-enabled/aaa-squatter"
rm "$SB/etc/nginx/sites-enabled/familytree"   # as on a host where the name was taken before we arrived
before=$(snap); run "nginx -t only warns: our name would conflict with an existing vhost -> rolled back" 1 nginx-https
has "  conflict reported"        "a server name now CONFLICTS with another vhost" "$OUT"
hasnt "  nginx was not reloaded" "reloaded sandbox nginx" "$OUT"
eq  "  files byte-identical to before" "$before" "$(snap)"
rm "$SB/etc/nginx/sites-enabled/aaa-squatter" "$SB/etc/nginx/sites-available/squatter"
ln -s ../sites-available/familytree "$SB/etc/nginx/sites-enabled/familytree"

cat > "$BASE/check-flaky.sh" <<FLAKY
#!/usr/bin/env bash
n=\$(cat "$BASE/check.count" 2>/dev/null || echo 0); n=\$((n+1)); echo \$n > "$BASE/check.count"
if [ \$n -eq 1 ] || [ \$n -ge 4 ]; then exit 0; fi
echo "FAIL  (stand-in) another site answers differently"; exit 1
FLAKY
chmod +x "$BASE/check-flaky.sh"; rm -f "$BASE/check.count"
fresh_src; echo '# edit' >> "$SRC2/nginx/snippets/familytree-headers.conf"
before=$(snap); FT_SANDBOX_SRC=$SRC2 FT_OTHER_SITES_CHECK=$BASE/check-flaky.sh run "another site differs AFTER the reload -> rolled back, reloaded again" 1 nginx-https
has "  loud message"             "ANOTHER SITE ANSWERS DIFFERENTLY AFTER THIS CHANGE." "$OUT"
eq  "  two reloads (apply, undo)" 2 "$(grep -c 'reloaded sandbox nginx' <<<"$OUT")"
eq  "  files byte-identical to before" "$before" "$(snap)"
eq  "  site still answers"       200 "$(c -o /dev/null -w '%{http_code}' "$S/healthz")"

fresh_src; sed -i '/^ssl_ciphers /d' "$SRC2/nginx/snippets/familytree-tls.conf"
FT_SANDBOX_SRC=$SRC2 run "tls snippet without our cipher list -> the installer's own check fails" 1 nginx-https
has "  it says which check"      "TLS 1.2 with a CBC cipher suite was ACCEPTED" "$OUT"
run "nginx-https with the real snippet again" 0 nginx-https
has "  cipher list in effect again" "TLS 1.2 with only CBC cipher suites refused" "$OUT"

# ---- the optional other-sites hook ----------------------------------------------------
sect "other-sites hook: present, absent, not executable, named"
cat > "$BASE/hook.sh" <<HOOK
#!/usr/bin/env bash
echo run >> "$BASE/hook.count"; echo "ok    (stand-in) other site answers as before"
HOOK
fresh_src; cp "$BASE/hook.sh" "$SRC2/check-other-sites.sh"; chmod 755 "$SRC2/check-other-sites.sh"
echo '# edit' >> "$SRC2/nginx/snippets/familytree-headers.conf"; rm -f "$BASE/hook.count"
FT_SANDBOX_SRC=$SRC2 run "check-other-sites.sh next to the installer -> run before and after the reload" 0 nginx-https
eq  "  run twice (before, after)"   2 "$(wc -l < "$BASE/hook.count")"
has "  its output is shown"         "(stand-in) other site answers as before" "$OUT"
hasnt "  no 'not checked' line"     "other sites: not checked" "$OUT"
# A host that has a hook keeps needing one: dirs records that, and from then on
# a hook that went missing or lost its exec bit stops every nginx stage.
REQ=$SB/etc/familytree/other-sites-required
rm -f "$BASE/hook.count"
FT_SANDBOX_SRC=$SRC2 run "dirs on a host with a hook -> other-sites-required written" 0 dirs
eq  "  0644 regular file"           "644 file" "$(kind "$REQ")"
has "  carries the marker"          "familytree-managed" "$(head -n 1 "$REQ")"
eq  "  dirs does not run the hook"  absent "$([[ -e $BASE/hook.count ]] && echo ran || echo absent)"
chmod 644 "$SRC2/check-other-sites.sh"; echo '# edit r' >> "$SRC2/nginx/snippets/familytree-headers.conf"
before=$(snap); FT_SANDBOX_SRC=$SRC2 run "required hook not executable -> refused" 1 nginx-https
has "  says why"                    "says this host serves other sites and needs the other-sites hook" "$OUT"
has "  names the file to delete if that is no longer so" "delete $REQ" "$OUT"
eq  "  nothing changed"             "$before" "$(snap)"
mv "$SRC2/check-other-sites.sh" "$BASE/hook.away"
FT_SANDBOX_SRC=$SRC2 run "required hook missing -> nginx-http refused" 1 nginx-http
eq  "  nothing changed"             "$before" "$(snap)"
FT_SANDBOX_SRC=$SRC2 run "required hook missing -> secret refused" 1 secret
FT_SANDBOX_SRC=$SRC2 run "required hook missing -> status still runs" 0 status
has "  and reports it"              "PROBLEM: $REQ is there, but no usable other-sites hook" "$OUT"
has "  the check line says so too"  "other sites: NOT CHECKED, although $REQ says this host needs it" "$OUT"
chmod 755 "$BASE/hook.sh"
FT_SANDBOX_SRC=$SRC2 FT_OTHER_SITES_CHECK=$BASE/hook.sh run "a hook named with FT_OTHER_SITES_CHECK satisfies it" 0 nginx-https
mv "$BASE/hook.away" "$SRC2/check-other-sites.sh"; chmod 755 "$SRC2/check-other-sites.sh"
before=$(snap); FT_SANDBOX_SRC=$SRC2 run "dirs again with the hook -> other-sites-required unchanged" 0 dirs
eq  "  nothing changed"             "$before" "$(snap)"
rm -f "$REQ"   # this host "no longer serves other sites": the hook is optional again
chmod 644 "$SRC2/check-other-sites.sh"; echo '# edit 2' >> "$SRC2/nginx/snippets/familytree-headers.conf"; rm -f "$BASE/hook.count"
FT_SANDBOX_SRC=$SRC2 run "check-other-sites.sh present but not executable -> said once, carries on" 0 nginx-https
eq  "  one line"                    1 "$(grep -c 'other sites: not checked (.*is not executable' <<<"$OUT")"
eq  "  not run"                     absent "$([[ -e $BASE/hook.count ]] && echo ran || echo absent)"
rm -f "$SRC2/check-other-sites.sh"; echo '# edit 3' >> "$SRC2/nginx/snippets/familytree-headers.conf"
FT_SANDBOX_SRC=$SRC2 run "no check-other-sites.sh -> said once, carries on" 0 nginx-https
eq  "  one line"                    1 "$(grep -c '^other sites: not checked (no .*check-other-sites.sh; the hook is optional' <<<"$OUT")"
hasnt "  nothing about FT_NO_OTHER_SITES" "FT_NO_OTHER_SITES" "$OUT"
chmod 755 "$BASE/hook.sh"; rm -f "$BASE/hook.count"
FT_OTHER_SITES_CHECK=$BASE/hook.sh run "FT_OTHER_SITES_CHECK names the hook (status runs it once)" 0 status
eq  "  run once"                    1 "$(wc -l < "$BASE/hook.count")"
before=$(snap); FT_OTHER_SITES_CHECK=$BASE/no-such-hook.sh run "FT_OTHER_SITES_CHECK names a missing file -> refused" 1 nginx-https
has "  says so"                     "is not an executable file" "$OUT"
eq  "  nothing changed"             "$before" "$(snap)"
run "nginx-https with the repository's files again" 0 nginx-https

# ---- the old password gate ------------------------------------------------------------
sect "files of the old temporary password gate are cleaned up"
for f in nginx-gate.conf gate.htpasswd gate-password.txt; do
  printf '# familytree-managed (written by deploy/install.sh gate)\nold\n' > "$SB/etc/familytree/$f"; chmod 600 "$SB/etc/familytree/$f"
done
run "status reports them" 0 status
eq  "  three notes"                 3 "$(grep -c 'left over from the old temporary password gate' <<<"$OUT")"
run "nginx-https removes them" 0 nginx-https
eq  "  gone"                        0 "$(ls "$SB/etc/familytree" | grep -c gate)"
printf '# familytree-managed (written by deploy/install.sh gate)\n' > "$SB/etc/familytree/nginx-gate.conf"
printf 'not ours\n' > "$SB/etc/familytree/gate.htpasswd"
run "a gate file without our marker is never removed" 1 nginx-https
has "  says why"                    "has no 'familytree-managed' line" "$OUT"
eq  "  still there"                 "not ours" "$(cat "$SB/etc/familytree/gate.htpasswd")"
rm -f "$SB/etc/familytree/gate.htpasswd"
# A vhost of an older version included nginx-gate*.conf. A hand-made file that
# matches it would silently stop applying with the new vhost: refused.
run "nginx-https (gate files gone)" 0 nginx-https
cp -a "$VH" "$BASE/vh.keep"
sed -i "0,/^server {/s||server {\n    include $SB/etc/familytree/nginx-gate*.conf;|" "$VH"
printf '# put here by hand\nadd_header X-Hand-Made 1;\n' > "$SB/etc/familytree/nginx-gate-extra.conf"
eq  "  (the stand-in old vhost passes nginx -t)" 0 "$("${NGX[@]}" -t >/dev/null 2>&1; echo $?)"
run "status names a stray file the old include matches" 0 status
has "  as a PROBLEM"                "PROBLEM: $SB/etc/familytree/nginx-gate-extra.conf matches the old vhost's include" "$OUT"
before=$(snap); run "nginx-https with such a file -> refused" 1 nginx-https
has "  names it"                    "$SB/etc/familytree/nginx-gate-extra.conf" "$OUT"
has "  says why"                    "would silently" "$OUT"
eq  "  nothing changed"             "$before" "$(snap)"
cp -a "$VH" "$BASE/vh.old"; cp -a "$BASE/vh.keep" "$VH"
run "the same file while the installed vhost has no such include -> not in the way" 0 nginx-https
cp -a "$BASE/vh.old" "$VH"; rm -f "$SB/etc/familytree/nginx-gate-extra.conf"
run "after it was looked at and removed -> nginx-https replaces the old vhost" 0 nginx-https
hasnt "  the include is gone"       "nginx-gate" "$(cat "$VH")"

# ---- rotation -------------------------------------------------------------------------
sect "secret rotation (vhost live: nginx -t + reload + checks)"
FT_ROTATE=1 run "FT_ROTATE=1 secret" 0 secret
eq "  app with the OLD secret now refuses nginx -> 403 (restart needed, as the installer says)" 403 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"
start_stub
eq "  after restarting the app -> 200" 200 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"

# ---- backing out and repairing ---------------------------------------------------------
sect "a file the live vhost includes is deleted by hand: repair and back-out"
INC=$SB/etc/familytree/nginx-proxy-secret.conf
LINK=$SB/etc/nginx/sites-enabled/familytree
ngt() { "${NGX[@]}" -t >/dev/null 2>&1; echo $?; }
other() { curl -s --cacert "$SB/etc/nginx/other.crt" --resolve "other.example.net:$HTTPS:127.0.0.1" "https://other.example.net:$HTTPS/"; }
inc_before=$(sha256sum < "$INC")
rm "$INC"
eq "without nginx-proxy-secret.conf, nginx -t fails for the whole host" 1 "$(ngt)"
before=$(snap); run "nginx-https cannot run in that state" 1 nginx-https
has "  it names the repair"       "run the 'secret' stage first" "$OUT"
eq  "  nothing changed"           "$before" "$(snap)"
fresh_src; echo '# edit' >> "$SRC2/nginx/snippets/familytree-headers.conf"
FT_SANDBOX_SRC=$SRC2 run "nginx-http (like every stage that needs a passing nginx -t) stops before changing anything" 1 nginx-http
has "  it says the error is in this project's own files" "names one of THIS project's own files" "$OUT"
has "  it names the repair"       "sudo deploy/install.sh secret" "$OUT"
has "  it names the way out"      "sudo deploy/install.sh disable" "$OUT"
eq  "  nothing changed"           "$before" "$(snap)"
run "secret puts the missing include back" 0 secret
has "  it kept the secret"        "keeping the existing secret" "$OUT"
has "  it reloaded nginx"         "reloaded sandbox nginx" "$OUT"
eq  "  byte-identical include"    "$inc_before" "$(sha256sum < "$INC")"
eq  "  0600"                      600 "$(stat -c %a "$INC")"
eq  "  nginx -t passes again"     0 "$(ngt)"
eq  "  the site answers, the app was not restarted" 200 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"

rm "$INC"
before=$(snap); run "disable works while nginx -t fails because of our vhost" 0 disable
eq  "  only the sites-enabled link is gone" "$(grep -v ' etc/nginx/sites-enabled/familytree$' <<<"$before")" "$(snap)"
eq  "  nginx -t passes again"     0 "$(ngt)"
has "  it reloaded nginx"         "reloaded sandbox nginx" "$OUT"
eq  "  the other site answers"    "other site" "$(other)"
eq  "  our name now ends at the host's default server (handshake rejected)" 35 \
    "$(curl -s -o /dev/null -m 10 --cacert "$CA" "${RES[@]}" "$S/"; echo $?)"
run "disable again -> nothing to do" 0 disable
has "  says so"                   "Nothing to do." "$OUT"
run "secret while disabled (nginx does not read the file)" 0 secret
hasnt "  no reload"               "reloaded sandbox nginx" "$OUT"
eq  "  same include again"        "$inc_before" "$(sha256sum < "$INC")"
run "nginx-https enables the site again" 0 nginx-https
eq  "  the site answers"          200 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"

before=$(snap); run "disable on a healthy host" 0 disable
eq  "  only the sites-enabled link is gone" "$(grep -v ' etc/nginx/sites-enabled/familytree$' <<<"$before")" "$(snap)"
eq  "  the other site answers"    "other site" "$(other)"
printf '# familytree-managed (written by deploy/install.sh gate)\n' > "$SB/etc/familytree/gate-password.txt"
run "disable while a gate file of an older install is left" 0 disable
has "  it is not enabled"         "Nothing to do." "$OUT"
run "nginx-https enables the site again" 0 nginx-https
eq  "  and removed the gate file" absent "$([[ -e $SB/etc/familytree/gate-password.txt ]] && echo there || echo absent)"
printf '# familytree-managed (written by deploy/install.sh gate)\n' > "$SB/etc/familytree/nginx-gate.conf"
run "disable (the uninstall path) with a gate file left" 0 disable
eq  "  removes it as well"        absent "$([[ -e $SB/etc/familytree/nginx-gate.conf ]] && echo there || echo absent)"
run "nginx-https enables the site again" 0 nginx-https

rm "$LINK"; ln -s ../sites-available/other-site "$LINK"
before=$(snap); run "disable refuses a sites-enabled/familytree link that is not ours" 1 disable
eq  "  nothing changed"           "$before" "$(snap)"
rm "$LINK"; ln -s ../sites-available/familytree "$LINK"

echo 'no_such_directive on;' > "$SB/etc/nginx/conf.d/99-broken-elsewhere.conf"
before=$(snap); run "disable when nginx -t fails for a reason that is not ours -> link put back" 1 disable
has "  says the fault is elsewhere" "the fault is not (only) in it" "$OUT"
hasnt "  nginx was not reloaded"  "reloaded sandbox nginx" "$OUT"
eq  "  nothing changed"           "$before" "$(snap)"
rm "$SB/etc/nginx/conf.d/99-broken-elsewhere.conf"
eq  "  the site still answers"    200 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"

run "status" 0 status
hasnt "  status reports no PROBLEM" "PROBLEM" "$OUT"
hasnt "  status never shows the secret" "$(sed -n 's/^FT_PROXY_SECRET=//p' "$SB/etc/familytree/proxy.env")" "$OUT"
has "  status shows both names"   "names: $C $A (from $SB/etc/familytree/site.env)" "$OUT"

# ---- one name only ---------------------------------------------------------------------
# The same host moves to a single name, the way an operator would do it:
# dirs with the new setting, disable, a certificate for the one name, then the
# full vhost again.
sect "single-host mode: $C alone, no alias"
FT_HOST=$C run "dirs with FT_HOST alone" 0 dirs
has "  says site.env changed"     "site.env changed" "$OUT"
has "  and that the names changed" "The names changed too" "$OUT"
eq  "  site.env holds one name" \
    "FT_HOST=$C|FT_ALIAS_HOST=|FT_HOSTS=$C|FT_PUBLIC_URL=https://$C|TZ=Europe/Budapest" \
    "$(grep -v '^#' "$SB/etc/familytree/site.env" | paste -sd'|' -)"
run "nginx-https before the certificate changes: the old one still covers the name" 0 nginx-https
eq  "  two servers now: :80 and the site" 2 "$(grep -c '^server {' "$VH")"
run "disable" 0 disable
rm -f "$SB/etc/letsencrypt/live/familytree/"*.pem
FT_FORCE_HTTP=1 run "nginx-http (FT_FORCE_HTTP=1, no certificate yet)" 0 nginx-http
eq  "  :80 server_name is the site alone" "server_name $C;" "$(grep -o 'server_name .*;' "$VH")"
hasnt "  the installer did not probe the alias" "http://$A/" "$OUT"
run "cert for one name" 0 cert
has "  certbot asked for the one name" "--cert-name familytree -d $C --non-interactive" "$OUT"
eq  "  certificate has the one name" "DNS:$C" "$(openssl x509 -in "$CA" -noout -ext subjectAltName | tail -n 1 | tr -d ' ')"
run "nginx-https" 0 nginx-https
hasnt "  no alias check"          "https://$A/" "$OUT"
has "  site checked"              "ok    https://$C/healthz         200" "$OUT"
eq  "  two servers: :80 and the site" 2 "$(grep -c '^server {' "$VH")"
eq  "  no forwarding server"      0 "$(grep -c 'return 302' "$VH")"
eq  "  the site's :443 server is unchanged" \
    "$(last_server "$BASE/r1/sites-available/familytree")" \
    "$(last_server "$VH")"
eq  "  nginx -t"                  0 "$(ngt)"
eq  "$C answers"                  200 "$(c -o /dev/null -w '%{http_code}' "$S/api/tree")"
eq  "$C http -> https"            "301 https://$C/a?b=1" "$(c -o /dev/null -w '%{http_code} %{redirect_url}' "http://$C:$HTTP/a?b=1")"
eq  "$A on :443 is no longer ours (default server rejects the handshake)" 35 \
    "$(c -o /dev/null "$F/"; echo $?)"
eq  "$A on :80 is no longer ours (default server: empty reply)" 52 \
    "$(c -o /dev/null "http://$A:$HTTP/"; echo $?)"
eq  "the other site answers"      "other site" "$(other)"
run "status" 0 status
hasnt "  status reports no PROBLEM" "PROBLEM" "$OUT"
has "  status says there is no alias" "one name, no forwarding alias" "$OUT"
has "  certificate covers every name" "covers every name" "$OUT"

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
(( FAIL == 0 ))

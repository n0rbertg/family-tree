#!/usr/bin/env bash
# Smoke test of the built image (familytree:current) on a spare loopback port.
#
# It starts ONE container named ft-smoke, with the same restrictions as
# compose.yaml but a throw-away tmpfs as /data and a random proxy secret, talks
# to it with curl the way nginx would and the way an intruder would, and
# removes that one container again. Nothing else on the host is touched and
# no sudo is needed.
#
# It also walks the sign-in path once: anonymous API requests are refused as
# JSON, "familytree admin invite" inside the container prints the first admin
# link, and POST /api/join (curl standing in for nginx: proxy secret + Host)
# accepts it. The control channel behind that command must not be reachable
# over the published port or by another user inside the container.
#
# With that session it uploads photos (made with python3 on the host): each
# comes back as a clean JPEG, a phone photo upright and without GPS, the
# refusals are typed, and a burst of large uploads stays inside the
# container's memory limit (the peak is printed).
#
# Then the tree's way between two sites: the administrator starts a tree,
# attaches a photo, downloads the ZIP export, and a second throw-away
# container (ft-smoke-import, on PORT+1) imports it through the same two
# routes the admin page uses. A backup bundle of each, checked with
# "familytree restore-check", must give the same canonical hash; the photo
# arrives byte for byte; undo import empties the second tree again.
#
#   scripts/smoke.sh            (or: make smoke)
#   PORT=18788 scripts/smoke.sh
set -euo pipefail

IMAGE="${IMAGE:-familytree:current}"
NAME="${NAME:-ft-smoke}"
PORT="${PORT:-18787}"
HOST_OK="csaladfa.example.org"
BASE="http://127.0.0.1:${PORT}"
SECRET="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"

fail=0
pass() { printf '  PASS  %s\n' "$1"; }
bad()  { printf '  FAIL  %s\n' "$1"; fail=1; }

# Only the two containers this script starts are ever removed.
NODATA="${NAME}-nodata"
IMPORTED="${NAME}-import"
PORT2=$((PORT + 1))
BASE2="http://127.0.0.1:${PORT2}"
cleanup() { docker rm -f "$NAME" "$NODATA" "$IMPORTED" >/dev/null 2>&1 || true; }
trap cleanup EXIT

if docker ps -a --format '{{.Names}}' | grep -qxE "$NAME|$NODATA|$IMPORTED"; then
  echo "a container named $NAME, $NODATA or $IMPORTED already exists; remove it first" >&2
  trap - EXIT
  exit 2
fi

for p in "$PORT" "$PORT2"; do
  if ss -ltnH "sport = :$p" 2>/dev/null | grep -q .; then
    echo "port $p is in use by something else; choose another: PORT=18797 $0 (it uses PORT and PORT+1)" >&2
    trap - EXIT
    exit 2
  fi
done

echo "== start $IMAGE as $NAME on 127.0.0.1:$PORT"
docker run -d --name "$NAME" \
  --read-only --cap-drop ALL --security-opt no-new-privileges --user 65532:65532 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m \
  --tmpfs /data:rw,noexec,nosuid,nodev,size=8m,uid=65532,gid=65532,mode=0700 \
  --memory 768m --memory-swap 768m --pids-limit 128 --cpus 1.0 \
  -e FT_PROXY_SECRET="$SECRET" \
  -e FT_HOSTS=csaladfa.example.org,family.example.org \
  -e FT_PUBLIC_URL=https://csaladfa.example.org \
  -e FT_DATA_DIR=/data -e TZ=Europe/Budapest -e GOMEMLIMIT=600MiB \
  -e FT_MIN_FREE_MB=1 \
  -p "127.0.0.1:${PORT}:8080" "$IMAGE" >/dev/null
# (FT_MIN_FREE_MB: the throw-away /data is 8 MB; with the real floor of 2 GB
# free the server would rightly refuse to write there.)

for _ in $(seq 1 50); do
  if [ "$(curl -s -o /dev/null -w '%{http_code}' -H "X-FT-Proxy-Secret: $SECRET" -H "Host: $HOST_OK" "$BASE/healthz" || true)" = 200 ]; then
    break
  fi
  sleep 0.2
done

# status <expected> <description> <curl args...>
status() {
  local want="$1" what="$2"; shift 2
  local got
  got="$(curl -s -o /dev/null -w '%{http_code}' "$@" || true)"
  if [ "$got" = "$want" ]; then pass "$what -> $got"; else bad "$what -> $got (want $want)"; fi
}
AS_NGINX=(-H "X-FT-Proxy-Secret: $SECRET" -H "Host: $HOST_OK")

echo "== direct access without the proxy secret is refused"
status 403 "GET / without secret"               -H "Host: $HOST_OK" "$BASE/"
status 403 "GET /healthz without secret"        -H "Host: $HOST_OK" "$BASE/healthz"
status 403 "GET /api/tree without secret"       -H "Host: $HOST_OK" "$BASE/api/tree"
status 403 "GET / with a wrong secret"          -H "X-FT-Proxy-Secret: $(printf '0%.0s' $(seq 64))" -H "Host: $HOST_OK" "$BASE/"
status 403 "GET / with Host 127.0.0.1, no secret" "$BASE/"
status 403 "OPTIONS * without secret"           -X OPTIONS --request-target '*' -H "Host: $HOST_OK" "$BASE/"

echo "== through 'nginx' (secret + allowed Host)"
status 200 "GET /"                               "${AS_NGINX[@]}" "$BASE/"
status 200 "GET / as family.example.org"              -H "X-FT-Proxy-Secret: $SECRET" -H "Host: family.example.org" "$BASE/"
status 200 "GET /person/I1 (app route)"          "${AS_NGINX[@]}" "$BASE/person/I1"
status 404 "GET /assets/nope-12345678.js"        "${AS_NGINX[@]}" "$BASE/assets/nope-12345678.js"
status 401 "GET /api/tree without a session"     "${AS_NGINX[@]}" "$BASE/api/tree"
status 404 "GET /api/nothing (no such route)"    "${AS_NGINX[@]}" "$BASE/api/nothing"
status 404 "GET /api%2fx (encoded slash)"        "${AS_NGINX[@]}" "$BASE/api%2fx"
status 404 "GET /API/x"                          "${AS_NGINX[@]}" "$BASE/API/x"
status 404 "GET /healthz%00 (control character)" "${AS_NGINX[@]}" "$BASE/healthz%00"
status 404 "GET /person%5cI1 (backslash)"        "${AS_NGINX[@]}" "$BASE/person%5cI1"
status 404 "GET /.env"                           "${AS_NGINX[@]}" "$BASE/.env"
status 405 "POST /"                              "${AS_NGINX[@]}" -X POST "$BASE/"
status 200 "GET /robots.txt"                     "${AS_NGINX[@]}" "$BASE/robots.txt"
status 200 "HEAD /"                              "${AS_NGINX[@]}" -I "$BASE/"
# nginx forwards at most 4 x 8 kB of request line and headers; that must pass.
# Above the app's own limit net/http answers a bare 431 itself (known limit,
# see internal/httpd/server.go): never reachable through nginx.
big8k="$(head -c 8000 /dev/zero | tr '\0' a)"
status 200 "4 x 8 kB request headers (nginx's maximum)" "${AS_NGINX[@]}" -H "X-A: $big8k" -H "X-B: $big8k" -H "X-C: $big8k" -H "X-D: $big8k" "$BASE/"
status 431 "40 kB request header"                "${AS_NGINX[@]}" -H "X-Big: $(head -c 40000 /dev/zero | tr '\0' a)" "$BASE/"

echo "== wrong Host is refused even with the secret"
status 421 "Host: evil.example.org"                   -H "X-FT-Proxy-Secret: $SECRET" -H "Host: evil.example.org" "$BASE/"
status 421 "Host: 127.0.0.1:$PORT"               -H "X-FT-Proxy-Secret: $SECRET" "$BASE/"
status 421 "Host: csaladfa.example.org:443"           -H "X-FT-Proxy-Secret: $SECRET" -H "Host: csaladfa.example.org:443" "$BASE/"

echo "== response headers of GET /"
headers="$(curl -s -D - -o /dev/null "${AS_NGINX[@]}" "$BASE/")"
printf '%s\n' "$headers" | sed 's/\r$//; s/^/    /'
want_csp="default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; font-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
has_header() { printf '%s\n' "$headers" | tr -d '\r' | grep -qixF "$1"; }
for h in \
  "Content-Security-Policy: $want_csp" \
  "X-Content-Type-Options: nosniff" \
  "Referrer-Policy: no-referrer" \
  "Cross-Origin-Opener-Policy: same-origin" \
  "Cross-Origin-Resource-Policy: same-origin" \
  "X-Frame-Options: DENY" \
  "X-Robots-Tag: noindex, nofollow" \
  "Cache-Control: no-store" \
  "Content-Type: text/html; charset=utf-8"; do
  if has_header "$h"; then pass "$h"; else bad "missing or different: $h"; fi
done
if printf '%s\n' "$headers" | grep -qi "$SECRET"; then bad "the secret is echoed in the headers"; else pass "secret not echoed in headers"; fi

echo "== page and assets"
page="$(curl -s "${AS_NGINX[@]}" "$BASE/")"
if printf '%s' "$page" | grep -qi "$SECRET"; then bad "the secret is echoed in the page"; else pass "secret not echoed in the page"; fi
if printf '%s' "$page" | grep -q 'Családfa'; then pass "page title has the Hungarian site name"; else bad "site name missing"; fi
assets="$(printf '%s' "$page" | grep -oE '(src|href)="/assets/[^"]+"' | sed -E 's/^[a-z]+="//; s/"$//' || true)"
[ -n "$assets" ] || bad "index.html references no /assets/ file"
for a in $assets; do
  ah="$(curl -s -D - -o /dev/null "${AS_NGINX[@]}" "$BASE$a" | tr -d '\r')"
  code="$(printf '%s\n' "$ah" | head -n 1 | awk '{print $2}')"
  cc="$(printf '%s\n' "$ah" | grep -i '^cache-control:' | cut -d' ' -f2-)"
  ct="$(printf '%s\n' "$ah" | grep -i '^content-type:' | cut -d' ' -f2-)"
  if [ "$code" = 200 ] && [ "$cc" = "public, max-age=31536000, immutable" ]; then
    pass "$a -> 200, $ct, $cc"
  else
    bad "$a -> $code, cache-control '$cc'"
  fi
done

echo "== /healthz"
hz="$(curl -s -w ' [%{http_code}]' "${AS_NGINX[@]}" "$BASE/healthz")"
if [ "$hz" = "ok [200]" ]; then pass "/healthz -> $hz"; else bad "/healthz -> $hz"; fi
if docker exec "$NAME" /familytree healthcheck; then pass "docker exec $NAME /familytree healthcheck -> exit 0"; else bad "healthcheck subcommand exit $?"; fi
ver="$(docker exec "$NAME" /familytree version)"
pass "version inside the container: $ver"

echo "== the API before anybody is signed in"
# json <description> <want status> <text the body must contain> <curl args...>
json() {
  local what="$1" want="$2" needle="$3"; shift 3
  local out code ctype body
  out="$(curl -s -D - "$@" || true)"
  code="$(printf '%s\n' "$out" | head -n 1 | awk '{print $2}')"
  ctype="$(printf '%s\n' "$out" | tr -d '\r' | grep -i '^content-type:' | head -n 1 | cut -d' ' -f2-)"
  body="$(printf '%s\n' "$out" | tr -d '\r' | sed '1,/^$/d')"
  if [ "$code" = "$want" ] && [ "$ctype" = "application/json" ] && printf '%s' "$body" | grep -qF -- "$needle"; then
    pass "$what -> $code $ctype, has $needle"
  else
    bad "$what -> $code '$ctype' (want $want application/json with $needle)"
  fi
}
# What the page sends with every POST (docs/API.md): nginx's stand-in adds the
# proxy secret and the Host, the "browser" the two headers of a same-origin POST.
AS_PAGE=("${AS_NGINX[@]}" -H "Content-Type: application/json" -H "X-FT-Request: 1" -H "Sec-Fetch-Site: same-origin" -H "Origin: https://$HOST_OK")
json "anonymous GET /api/me"                 401 '{"error":{"code":"not-signed-in"}}' "${AS_NGINX[@]}" "$BASE/api/me"
json "anonymous GET /api/admin/accounts"     401 '"not-signed-in"'                    "${AS_NGINX[@]}" "$BASE/api/admin/accounts"
json "GET /api/public on a new site"         200 '"initialised":false'                "${AS_NGINX[@]}" "$BASE/api/public"
json "POST /api/join with a made-up token"   200 '"outcome":"unknown"'                "${AS_PAGE[@]}" -d '{"token":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}' "$BASE/api/join"
json "POST /api/join from a sibling site (same parent domain)" 403 '"cross-origin"' \
  "${AS_NGINX[@]}" -H "Content-Type: application/json" -H "X-FT-Request: 1" -H "Origin: https://x.example.org" -H "Sec-Fetch-Site: same-site" \
  -d '{"token":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}' "$BASE/api/join"

echo "== 'familytree admin invite' inside the running container (bootstrap)"
LINK_RE='^https://csaladfa\.example\.org/join#[A-Za-z0-9_-]{43}$'
# join_as_new_device <token>: press the join button on a device without a cookie; prints headers and body.
join_as_new_device() { curl -s -D - "${AS_PAGE[@]}" -d "{\"token\":\"$1\"}" "$BASE/api/join" | tr -d '\r'; }

list_out="$(docker exec "$NAME" /familytree admin list 2>&1)" && list_rc=0 || list_rc=$?
if [ "$list_rc" = 0 ] && printf '%s' "$list_out" | grep -q 'no accounts yet'; then
  pass "admin list on a new site -> exit 0, says there are no accounts yet"
else
  bad "admin list on a new site -> exit $list_rc: $list_out"
fi

# Standard output is the link and nothing else; the explanation is on standard error.
link1="$(docker exec "$NAME" /familytree admin invite --name 'Teszt Elek' 2>/dev/null)" && inv_rc=0 || inv_rc=$?
token1="${link1#*#}"
if [ "$inv_rc" = 0 ] && [[ "$link1" =~ $LINK_RE ]]; then
  pass "admin invite -> exit 0, prints https://csaladfa.example.org/join#<43-character token> (FT_PUBLIC_URL)"
else
  bad "admin invite -> exit $inv_rc, standard output (${#link1} characters) is not the link"
fi
json "GET /api/public after the bootstrap"   200 '"initialised":true'                 "${AS_NGINX[@]}" "$BASE/api/public"

# A second run must not create a second first administrator: same account, new link.
second_err="$(docker exec "$NAME" /familytree admin invite --name 'Proba Bela' 2>&1 >/dev/null)" && inv2_rc=0 || inv2_rc=$?
link2="$(docker exec "$NAME" /familytree admin invite 2>/dev/null)" || true
token2="${link2#*#}"
if [ "$inv2_rc" = 0 ] && printf '%s' "$second_err" | grep -q 'A fresh sign-in link' && printf '%s' "$second_err" | grep -q 'Teszt Elek' \
   && ! grep -q 'Proba' <<<"$second_err" && [[ "$link2" =~ $LINK_RE ]] && [ "$link2" != "$link1" ]; then
  pass "admin invite again -> a new link for the same administrator, no second account"
else
  bad "admin invite again -> exit $inv2_rc: $second_err"
fi
admins="$(docker exec "$NAME" /familytree admin list --all 2>/dev/null | grep -cE '^a[0-9a-f]{10} ' || true)"
if [ "$admins" = 1 ]; then pass "admin list --all -> exactly one account"; else bad "admin list --all -> $admins accounts (want 1)"; fi

echo "== POST /api/join accepts the link (through the stand-in for nginx)"
replaced="$(join_as_new_device "$token1")"
if grep -q '"outcome":"expired"' <<<"$replaced"; then
  pass "the first link, replaced by the later ones -> outcome expired"
else
  bad "the replaced link is not answered with outcome expired"
fi
joined="$(join_as_new_device "$token2")"
if printf '%s\n' "$joined" | head -n 1 | grep -q ' 200' && printf '%s' "$joined" | grep -q '"outcome":"ok"' \
   && printf '%s' "$joined" | grep -q '"role":"admin"' && printf '%s' "$joined" | grep -q '"name":"Teszt Elek"'; then
  pass "POST /api/join with the newest link -> 200, outcome ok, the administrator 'Teszt Elek'"
else
  bad "POST /api/join with the newest link -> $(printf '%s' "$joined" | tail -n 1 | head -c 300)"
fi
set_cookie="$(printf '%s\n' "$joined" | grep -i '^set-cookie: __Host-ft_session=' | head -n 1 || true)"
for attr in 'HttpOnly' 'Secure' 'SameSite=Lax' 'Path=/'; do
  if printf '%s' "$set_cookie" | grep -qi -- "; $attr"; then pass "session cookie has $attr"; else bad "session cookie lacks $attr"; fi
done
if grep -qi '; Domain=' <<<"$set_cookie"; then bad "session cookie has a Domain attribute"; else pass "session cookie has no Domain (__Host-)"; fi
session="$(printf '%s' "$set_cookie" | sed -E 's/^[^:]+: (__Host-ft_session=[^;]+).*/\1/')"
json "GET /api/me with the session cookie"   200 '"role":"admin"'                     "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/me"
json "GET /api/me without the cookie"        401 '"not-signed-in"'                    "${AS_NGINX[@]}" "$BASE/api/me"
status 403 "GET /api/me with the cookie but no proxy secret" -H "Host: $HOST_OK" -H "Cookie: $session" "$BASE/api/me"

echo "== the control channel is not on the network and not for other users"
# It is a unix socket inside the container's private /tmp. Over TCP its paths are
# just paths of the website: nothing answers like the control channel.
status 403 "POST /v1/invite without the proxy secret" -X POST -H "Host: $HOST_OK" -H "Content-Type: application/json" -d '{}' "$BASE/v1/invite"
for p in /v1/invite /v1/reset-password /api/v1/invite /api/admin/invite; do
  out="$(curl -s -w '\n%{http_code}' "${AS_PAGE[@]}" -d '{}' "$BASE$p" || true)"
  code="$(printf '%s' "$out" | tail -n 1)"
  if { [ "$code" = 404 ] || [ "$code" = 405 ]; } && ! grep -q '/join#' <<<"$out"; then
    pass "POST $p through 'nginx' -> $code, no link"
  else
    bad "POST $p through 'nginx' -> $code"
  fi
done
ports="$(docker inspect "$NAME" --format '{{range $p, $b := .NetworkSettings.Ports}}{{$p}} {{end}}')"
if [ "$ports" = "8080/tcp " ]; then pass "the container publishes 8080/tcp and nothing else"; else bad "published ports: $ports"; fi
# Another user inside the container (and root, which has no capabilities here)
# cannot use the socket.
for uid in 12345 0; do
  other_out="$(docker exec -u "$uid" "$NAME" /familytree admin invite 2>&1)" && other_rc=0 || other_rc=$?
  if [ "$other_rc" = 1 ] && ! grep -q '/join#' <<<"$other_out" && grep -q 'may not use' <<<"$other_out"; then
    pass "admin invite as uid $uid inside the container -> exit 1, refused, no link"
  else
    bad "admin invite as uid $uid -> exit $other_rc: $(printf '%s' "$other_out" | grep -v '/join#' | head -c 300)"
  fi
done

echo "== a second instance on the same data folder refuses to start"
second_rc=0
second_out="$(docker exec "$NAME" /familytree serve 2>&1)" || second_rc=$?
if [ "$second_rc" = 1 ] && printf '%s' "$second_out" | grep -q 'already using the data folder'; then
  pass "second 'familytree serve' in the same container -> exit 1, says the data folder is in use"
else
  bad "second 'familytree serve' -> exit $second_rc: $second_out"
fi
hz="$(curl -s -w ' [%{http_code}]' "${AS_NGINX[@]}" "$BASE/healthz")"
if [ "$hz" = "ok [200]" ]; then pass "the first instance still answers /healthz -> $hz"; else bad "/healthz after the second instance's attempt -> $hz"; fi
# The second instance gave up before it came near the first one's control socket.
list_out="$(docker exec "$NAME" /familytree admin list 2>/dev/null || true)"
if grep -q 'Teszt Elek' <<<"$list_out"; then
  pass "the first instance still answers 'admin list' on its control socket"
else
  bad "'admin list' after the second instance's attempt"
fi

echo "== photos"
# Pictures are made here, with python3's zlib: PNGs of any size; a JPEG is
# whatever the server itself stored, with a phone's EXIF block spliced in.
PHOTOS="$(mktemp -d)"
trap 'cleanup; rm -rf "$PHOTOS"' EXIT
python3 -I - "$PHOTOS" <<'PY'
import os, struct, sys, zlib
out = sys.argv[1]
def chunk(t, d):
    return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
def png(name, w, h, ctype, pixel):
    # One row repeated: rows of a flat colour, compressed as they are made.
    row = b"\0" + pixel(w)
    z = zlib.compressobj(9)
    parts = [z.compress(row) for _ in range(h)]
    data = b"".join(parts) + z.flush()
    with open(os.path.join(out, name), "wb") as f:
        f.write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, ctype, 0, 0, 0))
                + chunk(b"IDAT", data) + chunk(b"IEND", b""))
# 300 x 200, left half red, right half blue
png("small.png", 300, 200, 2, lambda w: (b"\xff\x00\x00" * (w // 2)) + (b"\x00\x00\xff" * (w - w // 2)))
# 14000 x 14000 grey: 196 million pixels, just inside the 200 MB decoding
# budget; four shades, so that each is decoded and stored as a photo of its own
for i, shade in enumerate((0x80, 0x40, 0xc0, 0x20)):
    png("huge-grey%d.png" % i, 14000, 14000, 0, lambda w: bytes([shade]) * w)
# 12000 x 12000 colour: over the budget, refused before decoding
png("huge-rgb.png", 12000, 12000, 2, lambda w: b"\x10\x80\xf0" * w)
with open(os.path.join(out, "heic"), "wb") as f:
    f.write(b"\0\0\0\x18ftypheic\0\0\0\0mif1heic" + b"\0" * 64)
with open(os.path.join(out, "big"), "wb") as f:
    f.write(b"\xff\xd8\xff\xe0" + b"\0" * (33 << 20))
PY
ls -l "$PHOTOS" | sed 's/^/    /'

AS_UPLOAD=("${AS_NGINX[@]}" -H "X-FT-Request: 1" -H "Sec-Fetch-Site: same-origin" -H "Origin: https://$HOST_OK" -H "Cookie: $session")
# upload <file> <content type> [query]: prints "<status> <body>" on one line
upload() {
  local out
  out="$(curl -s -w '\n%{http_code}' "${AS_UPLOAD[@]}" -H "Content-Type: $2" --data-binary "@$1" "$BASE/api/media/upload${3:-}" || true)"
  printf '%s %s\n' "$(tail -n 1 <<<"$out")" "$(sed '$d' <<<"$out" | tr -d '\n')"
}
photo_id() { sed -nE 's/.*"id":"([0-9a-f]{64})".*/\1/p' <<<"$1"; }

up="$(upload "$PHOTOS/small.png" image/png)"
id="$(photo_id "$up")"
if [[ "$up" == 200\ * ]] && [ -n "$id" ] && grep -q '"width":300,"height":200' <<<"$up"; then
  pass "upload a PNG -> 200, photo $id 300x200"
else
  bad "upload a PNG -> $up"
fi
ph="$(curl -s -D - -o "$PHOTOS/got.jpg" "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/media/$id" | tr -d '\r')"
for h in "Content-Type: image/jpeg" "Cache-Control: private, max-age=31536000, immutable" "ETag: \"$id\"" \
         'Content-Disposition: inline; filename="photo.jpg"' "X-Content-Type-Options: nosniff"; do
  if grep -qixF "$h" <<<"$ph"; then pass "GET /api/media/{id}: $h"; else bad "GET /api/media/{id} lacks $h"; fi
done
if [ "$(sha256sum "$PHOTOS/got.jpg" | cut -c1-64)" = "$id" ] && [ "$(head -c 2 "$PHOTOS/got.jpg" | od -An -tx1 | tr -d ' ')" = ffd8 ]; then
  pass "the photo is a JPEG whose SHA-256 is its id"
else
  bad "the photo's bytes are not what its id names"
fi
status 304 "GET /api/media/{id} with If-None-Match" "${AS_NGINX[@]}" -H "Cookie: $session" -H "If-None-Match: \"$id\"" "$BASE/api/media/$id"
status 206 "GET /api/media/{id} with Range"         "${AS_NGINX[@]}" -H "Cookie: $session" -H "Range: bytes=0-9" "$BASE/api/media/$id"
status 200 "GET /api/media/{id}/thumb"              "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/media/$id/thumb"
status 200 "GET /api/media/{id}/avatar"             "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/media/$id/avatar"
json "GET /api/media/{id} without a session"  401 '"not-signed-in"' "${AS_NGINX[@]}" "$BASE/api/media/$id"
json "GET /api/media/<unknown id>"            404 '"not-found"'     "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/media/$(printf '0%.0s' $(seq 64))"

# A phone photo: the stored JPEG turned on its side by an EXIF orientation of
# 6, with a camera name and a GPS position. It must come back upright
# (200 x 300) without either.
python3 -I - "$PHOTOS/got.jpg" "$PHOTOS/phone.jpg" <<'PY'
import struct, sys
src, dst = sys.argv[1], sys.argv[2]
jpg = open(src, "rb").read()
def ifd(entries, extra_at):
    # entries: (tag, type, count, value bytes), values over 4 bytes stored after the IFD
    out, data = struct.pack(">H", len(entries)), b""
    base = extra_at + 2 + 12 * len(entries) + 4
    for tag, typ, count, val in entries:
        if len(val) <= 4:
            out += struct.pack(">HHI", tag, typ, count) + val.ljust(4, b"\0")
        else:
            out += struct.pack(">HHII", tag, typ, count, base + len(data))
            data += val
    return out + b"\0\0\0\0" + data
make = b"SmokeKamera\0"
gps_at = 8 + 2 + 12 * 3 + 4 + len(make)
ifd0 = ifd([(0x010F, 2, len(make), make), (0x0112, 3, 1, struct.pack(">H", 6)), (0x8825, 4, 1, struct.pack(">I", gps_at))], 8)
marker = b"GPSMARK-SMOKE\0"
gps = ifd([(0x0001, 2, 2, b"N\0"), (0x001B, 7, len(marker), marker)], gps_at)
tiff = b"MM\0\x2a" + struct.pack(">I", 8) + ifd0 + gps
app1 = b"Exif\0\0" + tiff
open(dst, "wb").write(jpg[:2] + b"\xff\xe1" + struct.pack(">H", len(app1) + 2) + app1 + jpg[2:])
PY
up="$(upload "$PHOTOS/phone.jpg" image/jpeg)"
pid="$(photo_id "$up")"
curl -s -o "$PHOTOS/phone-got.jpg" "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/media/$pid"
if [[ "$up" == 200\ * ]] && grep -q '"width":200,"height":300' <<<"$up" && ! grep -qa -e GPSMARK -e SmokeKamera -e Exif "$PHOTOS/phone-got.jpg"; then
  pass "a phone photo (EXIF orientation 6, GPS) -> stored upright 200x300, without EXIF or GPS"
else
  bad "phone photo -> $up"
fi
up="$(upload "$PHOTOS/small.png" image/png '?rotate=90')"
if grep -q '"width":200,"height":300' <<<"$up"; then pass "upload with ?rotate=90 -> 200x300"; else bad "rotate=90 -> $up"; fi

# expect <want status> <want code> <description> <upload args...>
expect() {
  local want="$1" code="$2" what="$3"; shift 3
  local got
  got="$(upload "$@")"
  if [[ "$got" == "$want "* ]] && grep -qF "\"code\":\"$code\"" <<<"$got"; then pass "$what -> $want $code"; else bad "$what -> $got (want $want $code)"; fi
}
expect 415 photo-format          "upload an iPhone HEIC"                     "$PHOTOS/heic" image/jpeg
expect 415 unsupported-media-type "upload as image/heic"                     "$PHOTOS/heic" image/heic
expect 422 photo-too-many-pixels "upload a 144-megapixel colour PNG"         "$PHOTOS/huge-rgb.png" image/png
expect 413 photo-too-large       "upload a 33 MiB body"                      "$PHOTOS/big" image/jpeg
expect 400 invalid-input         "upload with ?rotate=45"                    "$PHOTOS/small.png" image/png '?rotate=45'
json "upload from a sibling site (same parent domain)" 403 '"cross-origin"' "${AS_NGINX[@]}" -H "Cookie: $session" -H "X-FT-Request: 1" \
  -H "Origin: https://x.example.org" -H "Sec-Fetch-Site: same-site" -H "Content-Type: image/png" --data-binary "@$PHOTOS/small.png" "$BASE/api/media/upload"
json "upload without a session" 401 '"not-signed-in"' "${AS_NGINX[@]}" -H "X-FT-Request: 1" -H "Sec-Fetch-Site: same-origin" \
  -H "Origin: https://$HOST_OK" -H "Content-Type: image/png" --data-binary "@$PHOTOS/small.png" "$BASE/api/media/upload"

echo "== a burst of large uploads (memory of the container: limit 768 MiB)"
cid="$(docker inspect "$NAME" --format '{{.Id}}')"
cg="/sys/fs/cgroup/system.slice/docker-$cid.scope"
mem() { if [ -r "$cg/$1" ]; then echo $(( $(cat "$cg/$1") / 1048576 )); else echo "?"; fi; }
echo "    before: memory.current $(mem memory.current) MiB, memory.peak $(mem memory.peak) MiB"
# Sample docker stats as well (memory.peak is the cgroup's high-water mark).
( for _ in $(seq 1 120); do docker stats --no-stream --format '{{.MemUsage}}' "$NAME" 2>/dev/null; done ) >"$PHOTOS/stats" &
sampler=$!
t0="$(date +%s)"
# 1. a 196-megapixel PNG, decoded: the largest picture the budget lets in
up="$(upload "$PHOTOS/huge-grey0.png" image/png)"
if [[ "$up" == 200\ * ]] && grep -q '"width":2560,"height":2560' <<<"$up"; then
  pass "a 196-megapixel grey PNG -> 200, stored at 2560x2560 ($(( $(date +%s) - t0 )) s)"
else
  bad "196-megapixel PNG -> $up"
fi
# 2. eight at once from the same account: one is processed, the others are
#    turned away unread (429 photo-busy); with them, 33 MiB bodies and
#    over-budget pictures.
pids=()
for i in 1 2 3 4 5 6 7 8; do
  case $i in
    1|2|3|4) upload "$PHOTOS/huge-grey0.png" image/png >"$PHOTOS/burst.$i" & ;;
    5|6) upload "$PHOTOS/big" image/jpeg >"$PHOTOS/burst.$i" & ;;
    *) upload "$PHOTOS/huge-rgb.png" image/png >"$PHOTOS/burst.$i" & ;;
  esac
  pids+=($!)
done
wait "${pids[@]}" || true
summary="$(for i in 1 2 3 4 5 6 7 8; do printf '%s %s\n' "$(awk '{print $1}' "$PHOTOS/burst.$i")" "$(grep -oE '"code":"[a-z-]+"' "$PHOTOS/burst.$i" | head -n 1 | cut -d'"' -f4)"; done | sort | uniq -c | tr -s ' ' | paste -sd, -)"
unexpected="$(for i in 1 2 3 4 5 6 7 8; do awk '{print $1}' "$PHOTOS/burst.$i"; done | grep -vxE '200|413|422|429|503' || true)"
if [ -z "$unexpected" ] && grep -q 'photo-busy' <<<"$summary"; then
  pass "burst of 8 at once -> typed answers only:$summary"
else
  bad "burst of 8 at once ->$summary"
fi
# 3. one after the other, as the page sends them
seq_ok=0
for i in 1 2 3; do
  up="$(upload "$PHOTOS/huge-grey$i.png" image/png)"
  if [[ "$up" == 200\ * ]] && grep -q '"existed":false' <<<"$up"; then seq_ok=$((seq_ok + 1)); else bad "sequential large upload $i -> $up"; fi
done
[ "$seq_ok" = 3 ] && pass "three more 196-megapixel PNGs one after the other -> 200, each a new photo"
kill "$sampler" 2>/dev/null || true
wait "$sampler" 2>/dev/null || true
stats_max="$(sed -nE 's/^([0-9.]+)MiB.*/\1/p' "$PHOTOS/stats" | sort -n | tail -n 1)"
echo "    after:  memory.current $(mem memory.current) MiB, memory.peak $(mem memory.peak) MiB; highest docker stats sample ${stats_max:-?} MiB; $(( $(date +%s) - t0 )) s"
hz="$(curl -s -w ' [%{http_code}]' "${AS_NGINX[@]}" "$BASE/healthz")"
if [ "$hz" = "ok [200]" ]; then pass "/healthz after the burst -> $hz"; else bad "/healthz after the burst -> $hz"; fi
if [ "$(docker inspect "$NAME" --format '{{.State.OOMKilled}} {{.RestartCount}} {{.State.Running}}')" = "false 0 true" ]; then
  pass "the container was not OOM-killed and did not restart"
else
  bad "container state after the burst: $(docker inspect "$NAME" --format 'oom={{.State.OOMKilled}} restarts={{.RestartCount}} running={{.State.Running}}')"
fi
peak="$(mem memory.peak)"
if [ "$peak" = "?" ] || [ "$peak" -lt 700 ]; then pass "memory peak ${peak} MiB, under the 768 MiB limit with room"; else bad "memory peak ${peak} MiB"; fi
up="$(upload "$PHOTOS/small.png" image/png '?rotate=180')"
if [[ "$up" == 200\ * ]]; then pass "a small upload after the burst -> 200"; else bad "small upload after the burst -> $up"; fi

echo "== the tree's way to another site: export ZIP, import it there, compare"
# api <base> <cookie> <method> <path> [json]: prints "<status> <body>" on one line
api() {
  local out
  if [ "$3" = GET ]; then
    out="$(curl -s -w '\n%{http_code}' "${AS_NGINX[@]}" -H "Cookie: $2" "$1$4" || true)"
  else
    local body="${5:-}"
    [ -n "$body" ] || body='{}'
    out="$(curl -s -w '\n%{http_code}' "${AS_PAGE[@]}" -H "Cookie: $2" -d "$body" "$1$4" || true)"
  fi
  printf '%s %s\n' "$(tail -n 1 <<<"$out")" "$(sed '$d' <<<"$out" | tr -d '\n')"
}
field() { sed -nE "s/.*\"$1\":(\"([^\"]*)\"|([0-9]+)).*/\2\3/p" <<<"$2" | head -n 1; }
# check <description> <answer> <want status> <text the body must contain>...
check() {
  local what="$1" got="$2" want="$3"; shift 3
  if [[ "$got" != "$want "* ]]; then bad "$what -> $(head -c 300 <<<"$got")"; return; fi
  for n in "$@"; do
    if ! grep -qF -- "$n" <<<"$got"; then bad "$what -> no $n in $(head -c 300 <<<"$got")"; return; fi
  done
  pass "$what -> $want"
}
ADMIN_PW='Szilvafa-Kerites-47-Holdfeny'

got="$(api "$BASE" "$session" POST /api/admin/stepup/password "{\"new\":\"$ADMIN_PW\"}")"
check "set the admin password (opens the admin window)" "$got" 200 '"active":true'
got="$(api "$BASE" "$session" POST /api/tree/start '{"facts":{"given":"Elek","surname":"Teszt","sex":"M","birth":{"y":1961}}}')"
check "start with yourself" "$got" 200 '"linked":true'
me_person="$(field person "$got")"; rev="$(field rev "$got")"
got="$(api "$BASE" "$session" POST "/api/people/$me_person/relatives" "{\"rev\":$rev,\"relation\":\"child\",\"new\":{\"given\":\"Ágota\",\"surname\":\"Teszt\",\"sex\":\"F\"}}")"
check "add a child" "$got" 200 '"seq":'
up="$(upload "$PHOTOS/phone.jpg" image/jpeg "?person=$me_person")"
tree_photo="$(photo_id "$up")"
if [[ "$up" == 200\ * ]] && [ -n "$tree_photo" ]; then pass "a photo attached to the person -> $tree_photo"; else bad "upload with ?person= -> $up"; fi

ZIP="$PHOTOS/export.zip"
eh="$(curl -s -D - -o "$ZIP" "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/admin/export?format=zip" | tr -d '\r')"
today="$(date -u +%Y-%m-%d)"
for h in "Content-Type: application/zip" "Content-Disposition: attachment; filename=\"csaladfa-$today.zip\"" "Cache-Control: no-store"; do
  if grep -qixF "$h" <<<"$eh"; then pass "export: $h"; else bad "export lacks $h"; fi
done
# The archive: tree.ged and exactly the tree's photo, nothing else.
zip_check="$(python3 -I - "$ZIP" "$PHOTOS/zipmedia" <<'PY'
import hashlib, os, sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
os.makedirs(sys.argv[2], exist_ok=True)
names = sorted(z.namelist())
bad = [n for n in names if n != "tree.ged" and not (n.startswith("media/") and n.endswith(".jpg"))]
for n in names:
    if n.startswith("media/"):
        data = z.read(n)
        if hashlib.sha256(data).hexdigest() != n[6:-4]:
            bad.append(n + " (content)")
        open(os.path.join(sys.argv[2], n[6:]), "wb").write(data)
print(" ".join(names), "|", "BAD " + ",".join(bad) if bad else "ok")
PY
)"
if [[ "$zip_check" == "media/$tree_photo.jpg tree.ged | ok" ]]; then
  pass "the ZIP holds tree.ged and the tree's one photo, whole"
else
  bad "the ZIP: $zip_check"
fi
status 200 "GET /api/admin/export?format=ged" "${AS_NGINX[@]}" -H "Cookie: $session" "$BASE/api/admin/export?format=ged"
json "export without a session" 401 '"not-signed-in"' "${AS_NGINX[@]}" "$BASE/api/admin/export?format=zip"
got="$(api "$BASE" "$session" GET /api/admin/storage)"
check "GET /api/admin/storage" "$got" 200 '"people":2' '"photosReferenced":1'
got="$(api "$BASE" "$session" GET /api/admin/status)"
check "GET /api/admin/status" "$got" 200 '"alerts":[' '"state":"ready"'
if docker exec "$NAME" /familytree backup >"$PHOTOS/a.tar.gz" 2>"$PHOTOS/a.err"; then pass "backup bundle of $NAME"; else bad "backup of $NAME: $(cat "$PHOTOS/a.err")"; fi

echo "    start $IMAGE as $IMPORTED on 127.0.0.1:$PORT2"
docker run -d --name "$IMPORTED" \
  --read-only --cap-drop ALL --security-opt no-new-privileges --user 65532:65532 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m \
  --tmpfs /data:rw,noexec,nosuid,nodev,size=64m,uid=65532,gid=65532,mode=0700 \
  --memory 768m --memory-swap 768m --pids-limit 128 --cpus 1.0 \
  -e FT_PROXY_SECRET="$SECRET" \
  -e FT_HOSTS=csaladfa.example.org,family.example.org \
  -e FT_PUBLIC_URL=https://csaladfa.example.org \
  -e FT_DATA_DIR=/data -e TZ=Europe/Budapest -e GOMEMLIMIT=600MiB \
  -e FT_MIN_FREE_MB=1 \
  -p "127.0.0.1:${PORT2}:8080" "$IMAGE" >/dev/null
# (64 MB: an import books room for the largest file it may hold, 32 MiB, while
# it is carried out; tmpfs uses memory only for what is written.)
for _ in $(seq 1 50); do
  if [ "$(curl -s -o /dev/null -w '%{http_code}' "${AS_NGINX[@]}" "$BASE2/healthz" || true)" = 200 ]; then break; fi
  sleep 0.2
done
link3="$(docker exec "$IMPORTED" /familytree admin invite --name 'Import Admin' 2>/dev/null)" || true
joined2="$(curl -s -D - "${AS_PAGE[@]}" -d "{\"token\":\"${link3#*#}\"}" "$BASE2/api/join" | tr -d '\r')"
session2="$(printf '%s\n' "$joined2" | grep -i '^set-cookie: __Host-ft_session=' | head -n 1 | sed -E 's/^[^:]+: (__Host-ft_session=[^;]+).*/\1/' || true)"
if [ -n "${session2#*=}" ]; then pass "signed in on $IMPORTED"; else bad "no session on $IMPORTED"; fi
got="$(api "$BASE2" "$session2" POST /api/admin/stepup/password "{\"new\":\"$ADMIN_PW\"}")"
check "admin window on $IMPORTED" "$got" 200 '"active":true'
imp="$(curl -s -w '\n%{http_code}' "${AS_NGINX[@]}" -H "X-FT-Request: 1" -H "Sec-Fetch-Site: same-origin" -H "Origin: https://$HOST_OK" \
  -H "Cookie: $session2" -H "Content-Type: application/zip" --data-binary "@$ZIP" "$BASE2/api/admin/import" || true)"
imp="$(tail -n 1 <<<"$imp") $(sed '$d' <<<"$imp" | tr -d '\n')"
check "POST /api/admin/import (the ZIP) -> the analysis" "$imp" 200 '"format":"zip"' '"people":2' '"families":1' '"inFile":1' '"missing":0'
if grep -q -e 'Teszt' -e 'Ágota' <<<"$imp"; then bad "the analysis names a person"; else pass "the analysis names nobody"; fi
got="$(api "$BASE2" "$session2" POST /api/admin/import/confirm "{\"token\":\"$(field token "$imp")\"}")"
check "POST /api/admin/import/confirm" "$got" 200 '"state":"ready"' '"people":2'
undo_snapshot="$(field snapshot "$got")"
curl -s -o "$PHOTOS/b-photo.jpg" "${AS_NGINX[@]}" -H "Cookie: $session2" "$BASE2/api/media/$tree_photo"
if [ "$(sha256sum "$PHOTOS/b-photo.jpg" | cut -c1-64)" = "$tree_photo" ]; then pass "the photo is served on $IMPORTED, byte for byte"; else bad "the photo on $IMPORTED differs"; fi
if docker exec "$IMPORTED" /familytree backup >"$PHOTOS/b.tar.gz" 2>"$PHOTOS/b.err"; then pass "backup bundle of $IMPORTED"; else bad "backup of $IMPORTED: $(cat "$PHOTOS/b.err")"; fi

# restore-check on each bundle (with the photos beside it, as in a restore):
# one line, the hash of the canonical dump.
canon() {
  local dir="$PHOTOS/restore-$1"
  mkdir -p "$dir/media"
  tar -xzf "$PHOTOS/$1.tar.gz" -C "$dir" --no-same-owner
  cp "$PHOTOS/zipmedia/"*.jpg "$dir/media/"
  chmod -R a+rX "$dir"
  docker run --rm --network none --read-only --user "$(id -u):$(id -g)" -v "$dir:/restore:ro" "$IMAGE" restore-check /restore 2>"$PHOTOS/$1.check"
}
ca="$(canon a || true)"; cb="$(canon b || true)"
if [[ "$ca" =~ ^[0-9a-f]{64}$ ]] && [ "$ca" = "$cb" ]; then
  pass "restore-check: the same canonical hash on both sites ($ca)"
else
  bad "restore-check: '$ca' vs '$cb': $(cat "$PHOTOS/a.check" "$PHOTOS/b.check" | head -c 600)"
fi

got="$(api "$BASE2" "$session2" POST /api/admin/snapshots/restore "{\"snapshot\":\"$undo_snapshot\"}")"
check "undo import (restore the snapshot the import named)" "$got" 200 '"state":"empty"' '"people":0'
log2="$(docker logs "$IMPORTED" 2>&1)"
if grep -q -e 'Teszt' -e 'Ágota' -e "$SECRET" <<<"$log2"; then bad "a name or the secret is in $IMPORTED's log"; else pass "no name and no secret in $IMPORTED's log"; fi
docker rm -f "$IMPORTED" >/dev/null 2>&1 || true

echo "== container facts"
docker inspect "$NAME" --format '    user={{.Config.User}} readonly={{.HostConfig.ReadonlyRootfs}} capdrop={{.HostConfig.CapDrop}} secopt={{.HostConfig.SecurityOpt}} ports={{json .NetworkSettings.Ports}}'
docker stats --no-stream --format '    idle memory: {{.MemUsage}}   pids: {{.PIDs}}   cpu: {{.CPUPerc}}' "$NAME"
docker image ls --format '    image: {{.Repository}}:{{.Tag}} {{.ID}} {{.Size}}' "$IMAGE"

echo "== graceful stop"
t0="$(date +%s%N)"
docker stop --time 20 "$NAME" >/dev/null
ms=$(( ($(date +%s%N) - t0) / 1000000 ))
exit_code="$(docker inspect "$NAME" --format '{{.State.ExitCode}}')"
if [ "$exit_code" = 0 ] && [ "$ms" -lt 5000 ]; then pass "SIGTERM -> exit 0 in ${ms} ms"; else bad "stop: exit $exit_code after ${ms} ms"; fi
echo "== container log"
# The log is read once and searched without a pipeline: under pipefail a
# writer that grep -q hangs up on would turn "found" into "not found".
log="$(docker logs "$NAME" 2>&1)"
sed 's/^/    /' <<<"$log"
if grep -qF -- "$SECRET" <<<"$log"; then bad "the secret appears in the log"; else pass "secret not in the log"; fi
if [ -z "$token1" ] || [ -z "$token2" ] || [ -z "${session#*=}" ]; then
  bad "no token or session to look for in the log"
elif grep -qF -e "$token1" -e "$token2" -e "${session#*=}" <<<"$log"; then
  bad "an invite token or the session cookie appears in the log"
else
  pass "no invite token and no session cookie in the log"
fi
if grep -q -e 'Teszt' -e 'Proba' -e 'Ágota' <<<"$log"; then bad "an account's or a person's name appears in the log"; else pass "no account or person name in the log"; fi
if grep -q -e 'GPSMARK' -e 'SmokeKamera' <<<"$log"; then bad "a photo's metadata appears in the log"; else pass "no photo metadata in the log"; fi
if grep -q 'control channel open' <<<"$log"; then pass "the log says the control channel was opened"; else bad "no 'control channel open' line in the log"; fi

echo "== without a usable /data the server does not start, and says why"
# (Under compose Docker starts it again, and nginx shows its "the site is
# restarting" page until somebody has fixed the folder.)
docker run -d --name "$NODATA" \
  --read-only --cap-drop ALL --security-opt no-new-privileges --user 65532:65532 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m \
  -e FT_PROXY_SECRET="$SECRET" -e FT_HOSTS=csaladfa.example.org,family.example.org \
  -p "127.0.0.1:${PORT}:8080" "$IMAGE" >/dev/null
for _ in $(seq 1 50); do
  if [ "$(docker inspect "$NODATA" --format '{{.State.Running}}')" = false ]; then
    break
  fi
  sleep 0.2
done
state="$(docker inspect "$NODATA" --format 'running={{.State.Running}} exit={{.State.ExitCode}}')"
if [ "$state" = "running=false exit=1" ]; then pass "container without /data -> $state"; else bad "container without /data -> $state (want: running=false exit=1)"; fi
if docker logs "$NODATA" 2>&1 | grep -q 'cannot open the data folder'; then
  pass "the log says that the data folder cannot be opened"
else
  bad "the log does not say why the server did not start"
fi
log="$(docker logs "$NODATA" 2>&1)"
sed 's/^/    /' <<<"$log"
if grep -qF -- "$SECRET" <<<"$log"; then bad "the secret appears in the log"; else pass "secret not in the log"; fi
docker rm -f "$NODATA" >/dev/null 2>&1 || true

if [ "$fail" = 0 ]; then echo "SMOKE TEST PASSED"; else echo "SMOKE TEST FAILED"; exit 1; fi

#!/usr/bin/env bash
# familytree-managed: nightly backup of the family tree (host job, run by root from
# familytree-backup.timer). Installed as /usr/local/sbin/familytree-backup by
# deploy/backup/install-backup.sh. Runbook: docs/OPERATIONS.md, "Backups".
#
# What it does, in this order:
#   1. asks the running server for one consistent bundle (tree, accounts, journal,
#      snapshots, audit log), checks it, keeps the newest $KEEP in backups/bundles/
#   2. copies the photos beside them: media/, then trash/, then media/ again (a photo
#      moves between the two by rename; this order cannot miss one). The copies are
#      hard links: photos are never changed once stored, so a link protects against a
#      delete or a lost folder at no cost in disk space. A second disk is step 4.
#   3. saves the running image (so a restore does not need the source or a registry)
#   4. off-site copy to S3, only when /etc/familytree/backup.env exists
#   5. tells the server the outcome (shown in the admin area; /healthz turns 503 when
#      the last good run is older than 48 hours)
#
# It touches nothing outside /srv/familytree/backups, reads /srv/familytree/data and
# never prunes or deletes Docker images.
set -Eeuo pipefail
umask 077
export LC_ALL=C PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

SRV=${FT_SRV_DIR:-/srv/familytree}
DATA=$SRV/data
BK=$SRV/backups
CONTAINER=${FT_CONTAINER:-familytree}
KEEP=${FT_BACKUP_KEEP:-14}
ENV_FILE=${FT_BACKUP_ENV:-/etc/familytree/backup.env}
MIN_FREE_MB=1024

say() { printf '%s %s\n' "$(date -u +%H:%M:%SZ)" "$*"; }

STAGE=start
OFFSITE=none
RECORDED=0
record() { # <ok|failed> <detail>
  RECORDED=1
  docker exec -i "$CONTAINER" /familytree backup --record "$1" --offsite "$OFFSITE" --detail "$2" \
    || say "WARNING: the server did not take the record ($1)"
}
on_exit() {
  local code=$?
  rm -f -- "$BK"/.tmp-bundle.* 2>/dev/null || true
  if (( code != 0 && RECORDED == 0 )); then
    say "FAILED at: $STAGE (exit $code)"
    record failed "failed at: $STAGE" || true
  fi
  exit "$code"
}
trap on_exit EXIT

(( EUID == 0 )) || { echo "run as root" >&2; exit 2; }
[[ $KEEP =~ ^[0-9]+$ ]] && (( KEEP >= 2 )) || { echo "FT_BACKUP_KEEP must be a number, 2 or more" >&2; exit 2; }
[[ -d $DATA && -d $BK ]] || { echo "no $DATA or $BK" >&2; exit 2; }
exec 9>"$BK/.lock"
flock -n 9 || { echo "another backup is running" >&2; RECORDED=1; exit 1; }

STAGE="free disk space"
free_mb=$(df -Pm "$BK" | awk 'NR==2 {print $4}')
(( free_mb >= MIN_FREE_MB )) || { say "only ${free_mb} MB free"; exit 1; }

install -d -m 0700 "$BK/bundles" "$BK/photos" "$BK/photos/media" "$BK/photos/trash" "$BK/image"

# 1. the bundle -------------------------------------------------------------
STAGE="bundle"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
tmp=$BK/.tmp-bundle.$stamp
docker exec -i "$CONTAINER" /familytree backup > "$tmp"
STAGE="bundle check"
docker exec -i "$CONTAINER" /familytree backup --verify < "$tmp"
bundle=$BK/bundles/$stamp.tar.gz
mv -- "$tmp" "$bundle"
bundle_bytes=$(stat -c %s -- "$bundle")
say "bundle $stamp.tar.gz ($bundle_bytes bytes)"

# 2. the photos ---------------------------------------------------------------
STAGE="photos"
link_photos() { # <folder name>
  [[ -d $DATA/$1 ]] || return 0
  rsync -a --ignore-existing --link-dest="$DATA/$1/" --include='*.jpg' --exclude='*' "$DATA/$1/" "$BK/photos/$1/"
}
link_photos media
link_photos trash
link_photos media

# 3. old bundles, and photo copies no kept bundle needs -----------------------------
STAGE="pruning"
mapfile -t all < <(find "$BK/bundles" -maxdepth 1 -type f -name '*.tar.gz' -printf '%f\n' | sort)
if (( ${#all[@]} > KEEP )); then
  for old in "${all[@]:0:${#all[@]}-KEEP}"; do rm -f -- "$BK/bundles/$old"; say "dropped bundle $old"; done
fi
needed=$(mktemp "$BK/.tmp-bundle.needed.XXXXXX")
for b in "$BK"/bundles/*.tar.gz; do
  tar -xzOf "$b" MANIFEST.json | jq -r '(.media // [])[].id, (.snapshotMedia // [])[].id'
done | sort -u > "$needed"
dropped=0
while IFS= read -r -d '' f; do
  id=$(basename -- "$f" .jpg)
  # still in the data folder (link count above 1), or named by a kept bundle: keep
  [[ $(stat -c %h -- "$f") -gt 1 ]] && continue
  grep -qxF -- "$id" "$needed" && continue
  rm -f -- "$f"; dropped=$((dropped + 1))
done < <(find "$BK/photos" -type f -name '*.jpg' -print0)
rm -f -- "$needed"
photos=$(find "$BK/photos" -type f -name '*.jpg' | wc -l)
kept=$(find "$BK/bundles" -maxdepth 1 -type f -name '*.tar.gz' | wc -l)
say "$kept bundles kept, $photos photos ($dropped old copies dropped)"

# 4. the image ----------------------------------------------------------------
STAGE="image"
image_id=$(docker inspect --format '{{.Image}}' "$CONTAINER" | sed 's/^sha256://' | cut -c1-12)
if [[ -n $image_id && ! -s $BK/image/familytree-$image_id.tar.gz ]]; then
  docker save "$(docker inspect --format '{{.Config.Image}}' "$CONTAINER")" | gzip > "$BK/image/.tmp-image"
  mv -- "$BK/image/.tmp-image" "$BK/image/familytree-$image_id.tar.gz"
  say "image familytree-$image_id.tar.gz saved"
fi
# keep the two newest saved images (files in our own backup folder, not Docker images)
find "$BK/image" -maxdepth 1 -type f -name 'familytree-*.tar.gz' -printf '%T@ %p\n' | sort -rn | awk 'NR>2 {print $2}' \
  | while IFS= read -r f; do rm -f -- "$f"; done

# 5. off-site -------------------------------------------------------------------
STAGE="off-site copy"
if [[ -r $ENV_FILE ]]; then
  # shellcheck disable=SC1090
  bucket=$(sed -n 's/^FT_BACKUP_S3_BUCKET=\([a-z0-9.-]\{3,63\}\)$/\1/p' "$ENV_FILE" | head -n 1)
  region=$(sed -n 's/^FT_BACKUP_S3_REGION=\([a-z0-9-]\{1,30\}\)$/\1/p' "$ENV_FILE" | head -n 1)
  key_id=$(sed -n 's/^AWS_ACCESS_KEY_ID=\([A-Z0-9]\{16,128\}\)$/\1/p' "$ENV_FILE" | head -n 1)
  secret=$(sed -n 's/^AWS_SECRET_ACCESS_KEY=\(.\{20,128\}\)$/\1/p' "$ENV_FILE" | head -n 1)
  if [[ -n $bucket && -n $region && -n $key_id && -n $secret ]]; then
    # Only the key in backup.env is used: no profile, no config file of any user.
    s3() {
      env -i PATH="$PATH" HOME=/nonexistent AWS_ACCESS_KEY_ID="$key_id" AWS_SECRET_ACCESS_KEY="$secret" \
        AWS_DEFAULT_REGION="$region" AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null \
        aws s3 sync --only-show-errors --no-progress "$@"
    }
    if s3 --delete "$BK/bundles/" "s3://$bucket/bundles/" \
       && s3 --size-only "$BK/photos/" "s3://$bucket/photos/" \
       && s3 --delete "$BK/image/" "s3://$bucket/image/"; then
      OFFSITE=ok; say "off-site copy done"
    else
      OFFSITE=failed; say "WARNING: the off-site copy failed"
    fi
  else
    OFFSITE=failed; say "WARNING: $ENV_FILE is incomplete; no off-site copy"
  fi
  key_id=''; secret=''
else
  say "no $ENV_FILE: local backup only"
fi

# 6. the outcome ----------------------------------------------------------------
STAGE="record"
record ok "$kept bundles kept, $photos photos, last bundle $bundle_bytes bytes"
say "done (off-site: $OFFSITE)"

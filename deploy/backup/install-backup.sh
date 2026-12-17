#!/usr/bin/env bash
# familytree-managed: installs (or removes) the nightly backup job. Additive only: three
# files of our own, all named familytree-backup*, nothing else on the host is touched.
#
#   sudo deploy/backup/install-backup.sh install    copy the script and units, enable the timer
#   sudo deploy/backup/install-backup.sh run        run one backup now and show its log
#   sudo deploy/backup/install-backup.sh status     timer, last run, what is kept
#   sudo deploy/backup/install-backup.sh remove     disable the timer and remove the three files
#                                                   (backups already taken stay)
set -euo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
SCRIPT=/usr/local/sbin/familytree-backup
UNIT_DIR=/etc/systemd/system
MARK='familytree-managed'
(( EUID == 0 )) || { echo "run this with sudo" >&2; exit 1; }

ours() { [[ ! -e $1 ]] || { [[ -f $1 && ! -L $1 ]] && head -n 5 -- "$1" | grep -qF "$MARK"; } \
  || { echo "FAILED: $1 exists and is not ours; nothing changed" >&2; exit 1; }; }

case ${1:-} in
  install)
    for f in "$SCRIPT" "$UNIT_DIR/familytree-backup.service" "$UNIT_DIR/familytree-backup.timer"; do ours "$f"; done
    bash -n "$HERE/familytree-backup.sh"
    install -o root -g root -m 0755 "$HERE/familytree-backup.sh" "$SCRIPT"
    install -o root -g root -m 0644 "$HERE/familytree-backup.service" "$UNIT_DIR/familytree-backup.service"
    install -o root -g root -m 0644 "$HERE/familytree-backup.timer" "$UNIT_DIR/familytree-backup.timer"
    systemctl daemon-reload
    systemd-analyze verify "$UNIT_DIR/familytree-backup.timer" "$UNIT_DIR/familytree-backup.service" 2>&1 \
      | grep -F familytree-backup || true
    systemctl enable --now familytree-backup.timer
    systemctl list-timers familytree-backup.timer --no-pager
    ;;
  run)
    systemctl start familytree-backup.service || true
    journalctl -u familytree-backup.service -n 40 --no-pager -o cat
    systemctl show familytree-backup.service -p Result -p ExecMainStatus
    ;;
  status)
    systemctl list-timers familytree-backup.timer --no-pager || true
    systemctl show familytree-backup.service -p Result -p ExecMainStatus -p ExecMainExitTimestamp
    ls -la /srv/familytree/backups/bundles 2>/dev/null | tail -n 16 || true
    printf 'photos kept: %s\n' "$(find /srv/familytree/backups/photos -type f -name '*.jpg' 2>/dev/null | wc -l)"
    du -sh /srv/familytree/backups 2>/dev/null || true
    ;;
  remove)
    for f in "$SCRIPT" "$UNIT_DIR/familytree-backup.service" "$UNIT_DIR/familytree-backup.timer"; do ours "$f"; done
    systemctl disable --now familytree-backup.timer 2>/dev/null || true
    rm -f -- "$SCRIPT" "$UNIT_DIR/familytree-backup.service" "$UNIT_DIR/familytree-backup.timer"
    systemctl daemon-reload
    echo "removed; /srv/familytree/backups is untouched"
    ;;
  *) sed -n '2,10p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac

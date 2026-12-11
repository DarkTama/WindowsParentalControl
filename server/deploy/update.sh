#!/usr/bin/env bash
# Replaces the running pcserver with a new build, checks it, and rolls back on failure.
#
# Usage (on the VPS, as root or with sudo):
#   sudo /home/admin/deploy/update.sh /home/admin/pcserver.new
#
# Steps: copy the database to a backup, keep the current binary as pcserver.prev,
# move the new binary into place, restart the service, and check /healthz.
# If the check fails, the previous binary comes back and the service restarts on it.
set -euo pipefail

NEW_BIN="${1:-}"
INSTALL_DIR="${PCS_INSTALL_DIR:-/opt/pcserver}"
ENV_FILE="${PCS_ENV_FILE:-/etc/pcserver/pcserver.env}"
CLI="${PCS_CLI:-/usr/local/bin/pcserver-cli}"
SERVICE="${PCS_SERVICE:-pcserver}"

if [[ $EUID -ne 0 ]]; then
  echo "Run this script with sudo." >&2
  exit 1
fi
if [[ -z "$NEW_BIN" || ! -f "$NEW_BIN" ]]; then
  echo "Usage: sudo $0 /path/to/new/pcserver" >&2
  exit 2
fi

# Read the domain and health address from the same env file the service uses.
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
HEALTH_URL="${HEALTH_URL:-https://${PCS_DOMAIN}/healthz}"

echo "New build: $("$NEW_BIN" version)"
echo "1/4 Backing up the database before any change..."
BACKUP="/var/lib/pcserver/backups/pre-update-$(date +%Y%m%d-%H%M%S).db"
"$CLI" backup --out "$BACKUP"

echo "2/4 Keeping the current binary as pcserver.prev..."
if [[ -f "$INSTALL_DIR/pcserver" ]]; then
  install -m 0755 "$INSTALL_DIR/pcserver" "$INSTALL_DIR/pcserver.prev"
fi

echo "3/4 Installing the new binary and restarting..."
install -m 0755 "$NEW_BIN" "$INSTALL_DIR/pcserver"
systemctl restart "$SERVICE"

check() {
  for _ in 1 2 3 4 5 6; do
    if curl -fsS --max-time 10 "$HEALTH_URL" >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  return 1
}

echo "4/4 Checking $HEALTH_URL ..."
if check; then
  echo "Update finished. The new version is running."
  echo "Backup of the database before the update: $BACKUP"
  exit 0
fi

echo "The new version did not answer. Rolling back to pcserver.prev..." >&2
if [[ -f "$INSTALL_DIR/pcserver.prev" ]]; then
  install -m 0755 "$INSTALL_DIR/pcserver.prev" "$INSTALL_DIR/pcserver"
  systemctl restart "$SERVICE"
  if check; then
    echo "Rolled back. The previous version is running again." >&2
  else
    echo "Rollback also failed. Read the logs: journalctl -u $SERVICE -n 100" >&2
  fi
else
  echo "No pcserver.prev found, nothing to roll back to." >&2
fi
echo "If the database was changed by the new version, restore the backup: $BACKUP (see deploy/README.md)." >&2
exit 1

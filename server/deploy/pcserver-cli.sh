#!/usr/bin/env bash
# Runs one pcserver command as the pcserver user, with the settings from the env file.
# Install once:  sudo install -m 0755 /home/admin/deploy/pcserver-cli.sh /usr/local/bin/pcserver-cli
# Use:           sudo pcserver-cli pair --name "PC Rumah"
#                sudo pcserver-cli admin-invite
#                sudo pcserver-cli sessions revoke --all
set -euo pipefail

ENV_FILE="${PCS_ENV_FILE:-/etc/pcserver/pcserver.env}"
BIN="${PCS_BIN:-/opt/pcserver/pcserver}"

if [[ $# -lt 1 ]]; then
  echo "Usage: sudo pcserver-cli <command> [options]" >&2
  exit 2
fi

exec sudo -u pcserver bash -c 'set -a; . "$1"; set +a; shift; exec "$@"' _ "$ENV_FILE" "$BIN" "$@"

#!/bin/bash
# Installs the built program and restarts its service. Run with: sudo bash deploy.sh
set -euo pipefail
[ "$EUID" -eq 0 ] || { echo "Run with sudo."; exit 1; }
cd "$(dirname "$0")"
BIN=/usr/local/bin/assignmentapp
[ -x assignmentapp ] || { echo "Build first: go build -o assignmentapp ."; exit 1; }
check() {
    for _ in $(seq 50); do
        [ "$(curl -s -m 2 http://127.0.0.1:8080/healthz)" = ok ] && return 0
        sleep 0.2
    done
    return 1
}
BAK="$BIN.$(date +%Y%m%d%H%M%S).bak"
cp -p "$BIN" "$BAK"
install -m 755 assignmentapp "$BIN.new" && mv "$BIN.new" "$BIN"
systemctl restart assignmentapp || true
if check; then
    echo "Running. Previous version saved as $BAK"
else
    echo "New version did not start; restoring the previous one."
    cp -p "$BAK" "$BIN.new" && mv "$BIN.new" "$BIN"
    systemctl restart assignmentapp
    exit 1
fi

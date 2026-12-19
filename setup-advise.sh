#!/bin/bash
# Adds advise.riftbound.gg to BIND and Apache. Run with: sudo ADVISE_IP=<this server's address> bash setup-advise.sh
set -euo pipefail
[ "$EUID" -eq 0 ] || { echo "Run with sudo."; exit 1; }

ZONE=riftbound.gg
ZF=/var/cache/bind/db.riftbound.gg
IP=${ADVISE_IP:?Set ADVISE_IP to the address of this server}
VH=/etc/apache2/sites-available/advise.conf
STAMP=$(date +%Y%m%d%H%M%S)
TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT

echo "== DNS"
if grep -qE '^advise[[:space:]]' "$ZF"; then
    echo "advise record already present, leaving zone alone"
else
    OLD=$(grep -oP '^\s*\K\d+(?=\s*;\s*serial)' "$ZF")
    NEW=$(date +%Y%m%d)01
    [ "$NEW" -gt "$OLD" ] || NEW=$((OLD + 1))
    sed -E "s/^([[:space:]]*)$OLD([[:space:]]*;[[:space:]]*serial)/\1$NEW\2/" "$ZF" > "$TMP"
    printf '\nadvise\t\tIN\tA\t%s\n' "$IP" >> "$TMP"
    named-checkzone "$ZONE" "$TMP"
    cp -p "$ZF" "/root/db.riftbound.gg.$STAMP.bak"
    cat "$TMP" > "$ZF"      # keeps owner and permissions
    echo "serial $OLD -> $NEW, backup in /root"
fi
rndc reload "$ZONE"

echo "== Apache"
if [ -e "$VH" ]; then
    echo "$VH already exists, leaving it alone"
else
    cat > "$VH" <<'VHOST'
<VirtualHost *:80>
    ServerName advise.riftbound.gg
    ProxyPreserveHost On
    ProxyPass        / http://127.0.0.1:8080/
    ProxyPassReverse / http://127.0.0.1:8080/
    ErrorLog  ${APACHE_LOG_DIR}/advise_error.log
    CustomLog ${APACHE_LOG_DIR}/advise_access.log combined
</VirtualHost>
VHOST
fi
a2ensite advise
if ! apache2ctl configtest; then
    a2dissite advise
    echo "Apache config test failed; site disabled, Apache not reloaded."
    exit 1
fi
systemctl reload apache2

echo "== Check"
for _ in $(seq 50); do
    [ "$(dig @$IP advise.$ZONE +short +time=1 +tries=1)" = "$IP" ] &&
        curl -sf -o /dev/null -m 2 --resolve "advise.$ZONE:80:$IP" "http://advise.$ZONE/" && break
    sleep 0.2
done
echo "DNS:  $(dig @$IP advise.$ZONE +short)"
echo "HTTP: $(curl -s -m 5 --resolve advise.$ZONE:80:$IP http://advise.$ZONE/ | head -c 100)"

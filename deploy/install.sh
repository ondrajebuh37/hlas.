#!/bin/sh
# One-time server setup on Ubuntu/Debian (e.g. Oracle Cloud Always Free, Ampere A1).
# Run as root from the repository directory after building:  make build-arm64  (or make build)
#   sudo DOMAIN=hlas.example.cz sh deploy/install.sh dist/hlas-linux-arm64
set -eu
BIN=${1:?cesta k binárce}
DOMAIN=${DOMAIN:?nastavte DOMAIN}

id hlas >/dev/null 2>&1 || useradd --system --home /var/lib/hlas --shell /usr/sbin/nologin hlas
install -d -o hlas -g hlas -m 700 /var/lib/hlas /var/lib/hlas/data
install -m 755 "$BIN" /usr/local/bin/hlas
install -m 755 deploy/backup.sh /usr/local/bin/hlas-backup
install -d -m 750 /etc/hlas
if [ ! -f /etc/hlas/env ]; then
  cat > /etc/hlas/env <<CONF
HLAS_ENV=production
HLAS_ADDR=127.0.0.1:8080
HLAS_DB=/var/lib/hlas/data/hlas.db
HLAS_BASE_URL=https://$DOMAIN
HLAS_TRUST_PROXY=xff
HLAS_SECRET=$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')
OPERATOR_NAME=
OPERATOR_EMAIL=
CONF
  chmod 640 /etc/hlas/env; chgrp hlas /etc/hlas/env
  echo "Vytvořen /etc/hlas/env – doplňte údaje provozovatele."
fi
install -m 644 deploy/hlas.service /etc/systemd/system/hlas.service
systemctl daemon-reload && systemctl enable --now hlas

# Caddy for automatic HTTPS
if ! command -v caddy >/dev/null; then
  apt-get update && apt-get install -y caddy
fi
sed "s/hlas.example.cz/$DOMAIN/" deploy/Caddyfile > /etc/caddy/Caddyfile
systemctl reload caddy || systemctl restart caddy

( crontab -l 2>/dev/null | grep -v hlas-backup; echo "17 3 * * * /usr/local/bin/hlas-backup" ) | crontab -
echo "Hotovo: https://$DOMAIN  – moderátora vytvoříte: sudo -u hlas sh -c 'cd /var/lib/hlas && set -a && . /etc/hlas/env && hlas moderator add JMENO admin'"

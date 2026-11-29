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

# Oracle's Ubuntu images block everything except SSH in iptables; open the
# web ports (the cloud security list must allow them too).
if command -v iptables >/dev/null && ! iptables -C INPUT -p tcp -m multiport --dports 80,443 -j ACCEPT 2>/dev/null; then
  iptables -I INPUT 5 -p tcp -m multiport --dports 80,443 -j ACCEPT
  command -v netfilter-persistent >/dev/null && netfilter-persistent save || true
fi

# Caddy for automatic HTTPS, from the official repository: distribution
# packages can be too old for post-quantum key exchange (needs Caddy >= 2.10).
if ! command -v caddy >/dev/null; then
  apt-get update
  apt-get install -y debian-keyring debian-archive-keyring apt-transport-https curl gnupg
  curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/gpg.key | gpg --batch --yes --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
  curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt > /etc/apt/sources.list.d/caddy-stable.list
  apt-get update && apt-get install -y caddy
fi
sed "s/hlas.example.cz/$DOMAIN/" deploy/Caddyfile > /etc/caddy/Caddyfile
systemctl reload caddy || systemctl restart caddy

( crontab -l 2>/dev/null | grep -v hlas-backup; echo "17 3 * * * /usr/local/bin/hlas-backup" ) | crontab -
echo "Hotovo: https://$DOMAIN  – moderátora vytvoříte: sudo -u hlas sh -c 'cd /var/lib/hlas && set -a && . /etc/hlas/env && hlas moderator add JMENO admin'"

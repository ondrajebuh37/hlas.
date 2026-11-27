#!/bin/sh
# Restore a backup: ./restore.sh /var/lib/hlas/backups/hlas-YYYYMMDD-HHMMSS.db.gz
set -eu
[ $# -eq 1 ] || { echo "použití: $0 ZÁLOHA.db.gz"; exit 1; }
systemctl stop hlas
cd /var/lib/hlas
mkdir -p pre-restore && mv -f data/hlas.db* pre-restore/ 2>/dev/null || true
gunzip -c "$1" > data/hlas.db
chown -R hlas:hlas data
systemctl start hlas
echo "obnoveno z $1 (předchozí databáze v /var/lib/hlas/pre-restore)"

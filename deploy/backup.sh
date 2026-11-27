#!/bin/sh
# Daily online backup (safe while hlas runs). Keeps 14 days.
# cron: 17 3 * * *  /usr/local/bin/hlas-backup
set -eu
DIR=/var/lib/hlas/backups
install -d -o hlas -g hlas -m 700 "$DIR"
F="$DIR/hlas-$(date -u +%Y%m%d-%H%M%S).db"
cd /var/lib/hlas
set -a; . /etc/hlas/env; set +a
# Run as the service user so SQLite side files keep the right owner.
runuser -u hlas -- /usr/local/bin/hlas backup "$F"
gzip "$F"
find "$DIR" -name 'hlas-*.db.gz' -mtime +14 -delete
# Off-site copy recommended, e.g. rclone/restic to another provider (encrypted).

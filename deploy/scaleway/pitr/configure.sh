#!/bin/sh
# Run as root on the DB host. Keep the dedicated S3 key out of the DB container.
set -eu
umask 077
dir=${1:-/etc/currents/pitr}
if [ "$dir" = /etc/currents/pitr ]; then
    . /etc/currents/pitr-storage
    : "${PITR_BUCKET:?}" "${S3_ACCESS_KEY:?}" "${S3_SECRET_KEY:?}"
fi
mkdir -p "$dir"
cd "$dir"
test ! -f verified
mkdir -p db repo
if [ ! -e ca.key ]; then
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 -subj /CN=currents-pitr -keyout ca.key -out ca.crt
    for name in db repo; do
        cp ca.crt "$name/ca.crt"
        openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj "/CN=$name" -keyout "$name/key" -out "$name.csr"
        echo "subjectAltName=DNS:$name" > san
        openssl x509 -req -in "$name.csr" -CA ca.crt -CAkey ca.key -CAcreateserial -out "$name/cert" -days 1825 -extfile san
    done
fi
cat > db/pgbackrest.conf <<'CONF'
[currents]
pg1-path=/var/lib/postgresql/18/docker
pg1-user=appview
pg1-database=appview

[global]
repo1-host=repo
repo1-host-type=tls
repo1-host-ca-file=/etc/pgbackrest/ca.crt
repo1-host-cert-file=/etc/pgbackrest/cert
repo1-host-key-file=/etc/pgbackrest/key
repo1-retention-full=2
repo1-bundle=y
repo1-block=y
compress-type=zst
compress-level=1
start-fast=n
archive-timeout=180
log-level-file=off
CONF
cat > repo/pgbackrest.conf <<'CONF'
[currents]

[global]
tls-server-address=*
tls-server-auth=db=currents
tls-server-ca-file=/etc/pgbackrest/ca.crt
tls-server-cert-file=/etc/pgbackrest/cert
tls-server-key-file=/etc/pgbackrest/key
repo1-path=/pgbackrest
repo1-retention-full=2
log-level-file=off
CONF
if [ "$dir" = /etc/currents/pitr ]; then
    cat >> repo/pgbackrest.conf <<CONF
repo1-type=s3
repo1-s3-bucket=${PITR_BUCKET:?}
repo1-s3-endpoint=s3.fr-par.scw.cloud
repo1-s3-region=fr-par
repo1-s3-key=${S3_ACCESS_KEY:?}
repo1-s3-key-secret=${S3_SECRET_KEY:?}
CONF
fi
chown -R 999:999 db repo

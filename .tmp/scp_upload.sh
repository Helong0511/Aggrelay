#!/bin/bash
set -e
export SSHPASS='He800407@@'
HOST='root@47.103.121.97'
OPTS='-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null'

echo "=== Uploading aggrelay-api ==="
sshpass -e scp $OPTS /mnt/e/Aggrelay/.tmp/aggrelay-api $HOST:/data/Aggrelay/bin/aggrelay-api
echo "=== Uploading aggrelay-migrate ==="
sshpass -e scp $OPTS /mnt/e/Aggrelay/.tmp/aggrelay-migrate $HOST:/data/Aggrelay/bin/aggrelay-migrate
echo "=== Uploading aggrelay-bootstrap ==="
sshpass -e scp $OPTS /mnt/e/Aggrelay/.tmp/aggrelay-bootstrap $HOST:/data/Aggrelay/bin/aggrelay-bootstrap

echo "=== Setting perms ==="
sshpass -e ssh $HOST $OPTS "chmod 0755 /data/Aggrelay/bin/aggrelay-* && ls -lh /data/Aggrelay/bin/aggrelay-*"
echo "=== ALL DONE ==="

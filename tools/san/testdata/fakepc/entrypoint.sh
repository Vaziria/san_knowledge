#!/usr/bin/env bash
# The stand-in e2e PC: pdc's home on the shared path, the docker socket open
# to pdc, then sshd in the foreground.
set -e
mkdir -p /var/lib/sk-fakepc/home/pdc
chown pdc:pdc /var/lib/sk-fakepc/home/pdc
chmod 666 /var/run/docker.sock
ssh-keygen -A >/dev/null
exec /usr/sbin/sshd -D -e

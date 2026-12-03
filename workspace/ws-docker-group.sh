#!/bin/sh
# Runs as root through sudo: gives the workspace user the group id of the mounted Docker socket.
set -e
gid=$(stat -c %g /var/run/docker.sock)
getent group dockersock >/dev/null || groupadd -g "$gid" dockersock 2>/dev/null || groupadd dockersock
usermod -aG dockersock claude

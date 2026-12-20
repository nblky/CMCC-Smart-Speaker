#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# stdin is the exact host-built archive. No mount, mixer, service restart or
# flash operation. The regular invocation has no simulated-device arguments.
set -eu
export LC_ALL=C
umask 077
[ "$(uname -m)" = aarch64 ] && [ "$(id -u)" = 0 ] || exit 2
if [ "${1:-}" = --fixture ]; then
    echo 'FIXTURE ONLY'
    shift
else
    tr '\000' '\n' </sys/firmware/devicetree/base/compatible | grep -qx 'cmcc,cmcc-s1' || exit 2
    grep -qw 'root=ubi0:rootfs' /proc/cmdline || exit 2
    [ ! -e /run/cmcc-kws.pid ] && [ ! -d /run/cmcc-sserverd ] || exit 2
fi
[ "$#" = 1 ] && [ "${#1}" = 64 ] || exit 2
case "$1" in *[!0-9a-f]*) exit 2 ;; esac
awk '$2=="/tmp" {n++; if ($3=="tmpfs" && $4 !~ /noexec/) tmp=1} END {exit !(n==1 && tmp)}' /proc/mounts || exit 2
awk '$1=="MemAvailable:" && $2>=81920 {ok=1} END {exit !ok}' /proc/meminfo || exit 2
df -Pk /tmp | awk '$6=="/tmp" && $4>=40960 {ok=1} END {exit !ok}' || exit 2
scratch=$(mktemp -d /tmp/cmcc-test.XXXXXX)
cleanup() { cd /; rm -rf "$scratch"; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
cd "$scratch"
# Limit even a truncated or accidentally misdirected upload. Verify the
# complete hash before extracting any bytes as root.
head -c 20971521 >bundle.tar
[ "$(wc -c <bundle.tar)" -le 20971520 ] || exit 2
printf '%s  bundle.tar\n' "$1" | sha256sum -c -
tar -xf bundle.tar
rm bundle.tar
chmod 755 root root/usr root/usr/bin root/usr/lib root/usr/share root/usr/share/cmcc-kws root/lib
chmod 755 root/usr/bin/* root/lib/ld-linux-aarch64.so.1
chmod 644 root/lib/lib* root/usr/lib/* root/usr/share/cmcc-kws/*
chmod 700 isolated
nice -n 10 ./isolated

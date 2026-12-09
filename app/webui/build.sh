#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
test "$#" = 1 || { echo 'Usage: build.sh OVERLAY_DIR' >&2; exit 2; }
mkdir -p "$1/opt/sl1-web"
dest=$(cd "$1/opt/sl1-web" && pwd)
cd "$(dirname "$0")"
# Alpine's main BusyBox omits udhcpd. Ship its companion binary for USB DHCP.
if [ -n "${SL1_BUSYBOX_EXTRAS:-}" ]; then
    install -m 755 "$SL1_BUSYBOX_EXTRAS" "$dest/busybox-extras"
else
    docker run --rm --platform linux/arm64 -v "$dest:/out" alpine:3.22 sh -ec '
        apk add --no-cache busybox-extras >/dev/null
        install -m755 /bin/busybox-extras /out/busybox-extras'
fi
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$dest/sl1-web" .
install -m 755 start dhcp dhcp-client network-time provision-ap "$dest/"
install -m 644 COPYING "$dest/"


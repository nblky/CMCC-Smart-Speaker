#!/bin/sh
set -eu

firmware_source="$(dirname "$0")/../cmcc-s1/rootfs-overlay"
license=usr/share/licenses/rtw8723d/LICENCE.rtlwifi_firmware.txt
install -D -m 0644 "$firmware_source/$license" "$1/$license"

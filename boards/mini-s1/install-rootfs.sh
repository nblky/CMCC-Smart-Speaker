#!/bin/sh
set -eu

firmware_source="$(dirname "$0")/../cmcc-s1/rootfs-overlay"
license=usr/share/licenses/rtw8723d/LICENCE.rtlwifi_firmware.txt
install -D -m 0644 "$firmware_source/$license" "$1/$license"

revision=$(awk '$2 ~ /^rtl8723ds-bt-/ {
	sub(/^rtl8723ds-bt-/, "", $2)
	sub(/\.tar\.gz$/, "", $2)
	print $2
}' /project/tools/sources.lock)
radio="$1/lib/firmware/rtl_bt"
mkdir -p "$radio"
tar -xOzf "/project/.cache/sources/rtl8723ds-bt-$revision.tar.gz" \
	"RTL8723DS_BT_Linux-$revision/8723D/rtl8723d_fw" > "$radio/rtl8723ds_fw.bin"
install -m 0644 "$(dirname "$0")/rtl8723ds_config.bin" "$radio/rtl8723ds_config.bin"

if [ -r /cmcc-mini-s1-upgrade.pub ]; then
	install -D -m 0644 /cmcc-mini-s1-upgrade.pub "$1/etc/cmcc-mini-s1-upgrade.pub"
fi

if [ -x "$1/usr/bin/bluealsa" ]; then
	mkdir -p "$1/var/lib"
	ln -sfn /run/sl1-config/bluealsa "$1/var/lib/bluealsa"
fi

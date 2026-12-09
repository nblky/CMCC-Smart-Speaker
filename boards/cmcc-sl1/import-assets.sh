#!/bin/sh
# Import the public BSP sources and the per-model files from a local backup.
set -eu
[ "$#" = 1 ] || { echo "Usage: $0 SL1_WORKSPACE" >&2; exit 2; }
old=$(cd "$1" && pwd)
board=$(cd "$(dirname "$0")" && pwd)
cache="$board/../../.cache/sl1-bsp"
mkdir -p "$cache"
tmp=$(mktemp -d "$cache/import.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
mkdir firmware sounds
git -C "$old/work/bsp-ref/linux-4.4.22" archive --mtime=2000-01-01T00:00:00Z \
    55b9c73f0da2c6a4b1b5a10fee89917036a44a0d > gen2.tar
cp "$old/work/bsp-ref/lidar-b4632ac.tar.gz" .
stock="$old/private/wifi-stock/extracted/1953152975/aud8516p1v2-consys-slc-128-rootfs"
cp "$stock/vendor/firmware/WIFI_RAM_CODE_8167" "$stock"/lib/firmware/ROMv2_lm_patch_1_[01]_hdr.bin firmware/
for cue in $(awk '$2 ~ /^sounds\// { print $2 }' "$board/assets.sha256"); do
    cp "$old/work/sl1-web-startup/flash-final/root/sl1-wake-test/$cue" "$cue"
done
shasum -a 256 -c "$board/assets.sha256"
cp -R gen2.tar lidar-b4632ac.tar.gz firmware sounds "$cache/"

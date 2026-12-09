#!/bin/sh
# Pack the second-stage U-Boot and the Linux it will receive into two FITs.
set -eu
test "$#" = 2 || { echo 'Usage: pack.sh UBOOT_BUILD_DIR LINUX_BUILD_DIR' >&2; exit 2; }

stage=$(cd "$1" && pwd)
linux=$(cd "$2" && pwd)
project=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

sh "$project/mainline/pack-kernel-lz4.sh" "$stage/u-boot-cmcc-sl1.bin" u-boot.lz4
cp "$stage/u-boot-cmcc-sl1.dtb" u-boot.dtb
sed -e 's/CMCC SL1 mainline USB boot probe/CMCC SL1 second-stage USB Fastboot/' \
    -e 's/Linux 6.12.30 with USB reporting initramfs/U-Boot 2026.01 RAM stage/' \
    -e 's/Image\.lz4/u-boot.lz4/' -e 's/cmcc-sl1\.dtb/u-boot.dtb/' \
    "$project/mainline/probe.its" > stage.its
mkimage -f stage.its BOOTIMG1-uboot-stage.itb
test "$(wc -c < BOOTIMG1-uboot-stage.itb)" -le 6029312

cp "$linux/Image" "$linux/cmcc-sl1.dtb" .
kernel_release=''
if [ -f "$linux/kernel.release" ]; then
    kernel_release=" $(cat "$linux/kernel.release")"
fi
sed -e 's/CMCC SL1 mainline USB boot probe/CMCC SL1 Linux RAM image for U-Boot/' \
    -e "s/Linux 6.12.30 with USB reporting initramfs/Linux$kernel_release with BusyBox RAM root/" \
    -e 's/Image\.lz4/Image/' -e 's/compression = "lz4"/compression = "none"/' \
    "$project/mainline/probe.its" > linux-ram.its
mkimage -f linux-ram.its linux-ram.itb
test "$(wc -c < linux-ram.itb)" -le 16777216

cp BOOTIMG1-uboot-stage.itb linux-ram.itb stage.its linux-ram.its "$stage/"

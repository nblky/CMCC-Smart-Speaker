#!/bin/sh
# Test-only ARM64 virt kernel for reading the SL1 NAND image in QEMU.
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
archive=$(awk '$2 ~ /^linux-[0-9]/ {print $2}' /project/tools/sources.lock)
tar -xJf "/project/.cache/sources/$archive" --strip-components=1
export ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu-
cp /project/boards/cmcc-sl1/linux/base.config .config
scripts/config -e MTD_NAND_NANDSIM -e VIRTIO_MENU -e VIRTIO_MMIO -e VIRTIO_BLK \
    --set-str LOCALVERSION "-sl1-nandsim" -e RD_GZIP
make olddefconfig >/dev/null
for sym in COMPAT_32BIT_TIME MTD_NAND_NANDSIM VIRTIO_BLK VIRTIO_MMIO MTD_UBI_BLOCK SQUASHFS_XZ RD_GZIP; do grep -Fx "CONFIG_$sym=y" .config; done
make -j "${JOBS:-8}" Image
install -m 644 arch/arm64/boot/Image /project/out/cmcc-sl1/nandsim-Image

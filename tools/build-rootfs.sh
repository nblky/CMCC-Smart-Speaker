#!/bin/sh
set -eu
buildroot=buildroot-2026.02.3
src=/build/$buildroot
out=/build/cmcc-s1
images=/project/out/cmcc-s1/rootfs
mkdir -p /build "$images"
if [ ! -d "$src" ]; then
    tar -xJf "/project/.cache/sources/$buildroot.tar.xz" -C /build
fi
if [ ! -x /build/toolchain/bin/aarch64-none-linux-gnu-gcc ]; then
    archive=/project/.cache/sources/arm-gnu-toolchain-14.3.rel1-aarch64-aarch64-none-linux-gnu.tar.xz
    unpack=$(mktemp -d /build/toolchain.XXXXXX)
    trap 'rm -rf "$unpack"' EXIT
    tar -xJf "$archive" --strip-components=1 -C "$unpack"
    mv "$unpack" /build/toolchain
    trap - EXIT
fi
if [ ! -f "$out/.config" ] || ! cmp -s /project/configs/cmcc_s1_defconfig "$out/cmcc_s1_defconfig.input"; then
    make -C "$src" O="$out" BR2_EXTERNAL=/project cmcc_s1_defconfig
    cp /project/configs/cmcc_s1_defconfig "$out/cmcc_s1_defconfig.input"
fi
if [ -d "$out/build/cmcc-web-1" ]; then
    make -C "$out" -j "${JOBS:-9}" BR2_DL_DIR=/downloads cmcc-web-rebuild
fi
# A 64 MiB XZ dictionary exhausts the S1 during full initramfs extraction.
make -C "$out" -j "${JOBS:-9}" BR2_DL_DIR=/downloads \
    ROOTFS_CPIO_COMPRESS_CMD='xz -C crc32 -c --lzma2=preset=9,dict=8MiB'
cp "$out/images/rootfs.cpio.xz" "$out/images/rootfs.ubi" "$out/images/rootfs.ubifs" "$out/.config" "$images/"

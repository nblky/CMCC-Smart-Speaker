#!/bin/sh
set -eu
buildroot=buildroot-2026.02.3
src=/build/$buildroot
config=/project/configs/cmcc_sl1_defconfig
out=/build/cmcc-sl1
staging=/project/out/cmcc-sl1/buildroot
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
if [ ! -f "$out/.config" ] || ! cmp -s "$config" "$out/defconfig.input"; then
    make -C "$src" O="$out" BR2_EXTERNAL=/project cmcc_sl1_defconfig
    cp "$config" "$out/defconfig.input"
fi
if [ -d "$out/build/cmcc-web-1" ]; then
    make -C "$out" BR2_DL_DIR=/downloads cmcc-web-dirclean
fi
make -C "$out" -j "${JOBS:-8}" BR2_DL_DIR=/downloads cmcc-web
install -m 0755 "$out/target/usr/bin/cmcc-web" "$staging/sl1-web"

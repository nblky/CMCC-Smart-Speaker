#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# SDIO driver source and patch order from CMCC-Smart-Speaker PR #1 (9537e8c).
set -eu
radio=$(dirname "$0")
out=$1
archive=$(awk '$2 ~ /^aic8800-/ {print $2}' "$radio/sources.lock")
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT
(cd /project/.cache/sources && awk '{print $1 "  " $2}' "$radio/sources.lock" | sha256sum -c -)
tar -xzf "/project/.cache/sources/$archive" --strip-components=1 -C "$src"
find "$src/src" "$src/debian/patches" -type f \( -name '*.c' -o -name '*.h' -o -name '*.patch' -o -name Makefile -o -name Kconfig \) -exec sed -i 's/\r$//' {} +
while read -r patch_name || [ -n "$patch_name" ]; do
    case "$patch_name" in ''|'#'*) continue ;; esac
    patch -s -d "$src" -p1 -l --batch --no-backup-if-mismatch < "$src/debian/patches/$patch_name"
done < "$src/debian/patches/series"
base=$src/src/SDIO/driver_fw
driver=$base/driver/aic8800
sed -i 's/sdio_err("Interrupt but no data\\n");/sdio_dbg("Interrupt but no data\\n");/' "$driver/aic8800_bsp/aicsdio.c"
make -j "${JOBS:-8}" M="$driver" CONFIG_PLATFORM_UBUNTU=y CONFIG_USE_FW_REQUEST=n modules
mkdir -p "$out/modules" "$out/licenses"
for name in aic8800_bsp aic8800_fdrv aic8800_btlpm; do
    module=$out/modules/$name.ko
    "${CROSS_COMPILE}strip" --strip-debug -o "$module" "$driver/$name/$name.ko"
    scripts/sign-file sha256 certs/signing_key.pem certs/signing_key.x509 "$module"
    grep -aqF "vermagic=$(cat include/config/kernel.release) " "$module"
done
# 0082 + 0182 use D80 (including the H variant). D40N/LN/WN use D80N.
# Only ship the normal UART build, without RF test, IPC or BT-over-SDIO images.
rm -rf "$out/firmware"
for family in aic8800D80 aic8800D80N; do
    mkdir -p "$out/firmware/$family"
    for srcfile in "$base/fw/$family/"*; do
        case "${srcfile##*/}" in
            lmacfw_rf_*|*_rf_*|*_ipc.bin|fmacfwbt_*) continue ;;
        esac
        cp "$srcfile" "$out/firmware/$family/"
    done
done
for file in fmacfw_8800d80_u02.bin fmacfw_8800d80_h_u02.bin fw_adid_8800d80_u02.bin \
            fw_patch_8800d80_u02.bin fw_patch_table_8800d80_u02.bin fw_patch_8800d80_u02_ext0.bin; do
    test -s "$out/firmware/aic8800D80/$file"
done
test -s "$out/firmware/aic8800D80N/fmacfw_calib_8800d80n_u02.bin"
cp certs/signing_key.x509 "$out/"
cp "$src/debian/copyright" "$radio/sources.lock" "$out/licenses/"
cp LICENSES/preferred/GPL-2.0 "$out/licenses/"
(cd "$out" && sha256sum Image.gz meson-axg-cmcc-s1.dtb signing_key.x509 modules/*.ko firmware/*/* > radio.sha256)

#!/bin/sh
set -eu
project=${PROJECT_DIR:-/project}
board=$project/boards/cmcc-s1
sources=$project/.cache/sources
release=/out
work=$(mktemp -d)
aic_work=$(mktemp -d)
trap 'rm -rf "$work" "$aic_work"' EXIT
archive=$(awk '$2 ~ /^linux-[0-9]/ {print $2}' "$project/tools/sources.lock")
tar -xJf "$sources/$archive" --strip-components=1 -C "$work"
cd "$work"
patch -p1 < "$board/linux/meson-nand-cmcc-s1.patch"
patch -p1 < "$board/linux/cmcc-s1-audio-wifi.patch"
patch -p1 < "$board/linux/cmcc-s1-adc-keys.patch"
patch -p1 < "$board/linux/scpi-cpufreq-opp.patch"
patch -p1 < "$board/linux/scpi-thermal.patch"
patch -p1 < "$board/linux/scpi-s1-cooling.patch"
cp "$board/linux/cmcc-s1-reset.c" drivers/firmware/
printf '\nobj-y += cmcc-s1-reset.o\n' >> drivers/firmware/Makefile
cp "$board"/linux/*.dts arch/arm64/boot/dts/amlogic/
cp "$board/linux/cmcc_s1_audio_defconfig" arch/arm64/configs/
mkdir -p cmcc-s1-firmware
for file in regulatory.db regulatory.db.p7s; do
    tar -xOJf "$sources/wireless-regdb-2026.05.30.tar.xz" "wireless-regdb-2026.05.30/$file" > "cmcc-s1-firmware/$file"
done
if [ "${1:-}" = radio-ram ]; then
    release=/diag/kernel
fi
if [ "${1:-}" = migration ]; then
    cp "$board/migration/recovery-window.h" drivers/mtd/parsers/cmcc-recovery-window.h
    patch -F0 -p1 < "$board/migration/ofpart.patch"
fi
export ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu-
make cmcc_s1_audio_defconfig
sh "$project/boards/common/kernel-profile.sh"
grep -qx CONFIG_PSTORE_RAM=y .config
grep -qx 'CONFIG_USB_CONFIGFS_NCM=y' .config
grep -qx 'CONFIG_MODULES=y' .config
grep -qx 'CONFIG_BT_HCIUART_H4=y' .config
if [ "${1:-}" = dvfs-ram ]; then
    release=/diag/kernel
    cp "$board/dvfs/ram-radio.c" drivers/firmware/cmcc-factory.c
    patch -p1 < "$board/dvfs/scpi-trace.patch"
    patch -p1 < "$board/dvfs/thermal-test.patch"
    cp "$board/dvfs/pwm.c" drivers/cpufreq/s1-pwm.c
    printf '\nobj-y += s1-pwm.o\n' >> drivers/cpufreq/Makefile
    scripts/config --enable CPU_FREQ_GOV_POWERSAVE --disable CPU_FREQ_DEFAULT_GOV_SCHEDUTIL \
        --enable CPU_FREQ_DEFAULT_GOV_POWERSAVE --enable CPU_FREQ_GOV_SCHEDUTIL \
        --enable CPU_FREQ_GOV_PERFORMANCE --enable RD_GZIP --disable MTD_NAND_MESON \
        --enable PERF_EVENTS --enable HW_PERF_EVENTS --enable ARM_PMU --enable ARM_PMUV3 \
        --enable THERMAL_EMULATION
    make ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu- olddefconfig
    aarch64-linux-gnu-gcc -Wall -Wextra -Werror -O2 -static "$board/dvfs/diag.c" -o /diag/init
fi
make -j "${JOBS:-8}" ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu- Image.gz amlogic/meson-axg-cmcc-s1.dtb modules

aic_archive=$(awk '$2 ~ /^aic8800-/ {print $2}' "$project/tools/sources.lock")
tar -xzf "$sources/$aic_archive" --strip-components=1 -C "$aic_work"
find "$aic_work/src" "$aic_work/debian/patches" -type f \
    \( -name '*.c' -o -name '*.h' -o -name '*.patch' -o -name 'Makefile' -o -name 'Kconfig' \) \
    -exec sed -i 's/\r$//' {} +
while IFS= read -r p || [ -n "$p" ]; do
    p=${p%%#*}
    p=$(printf '%s' "$p" | tr -d ' \t\r')
    [ -n "$p" ] || continue
    patch -d "$aic_work" -p1 -l --batch --no-backup-if-mismatch < "$aic_work/debian/patches/$p"
done < "$aic_work/debian/patches/series"

aicsdio_src=$aic_work/src/SDIO/driver_fw/driver/aic8800
sed -i 's/sdio_err("Interrupt but no data\\n");/sdio_dbg("Interrupt but no data\\n");/g' "$aicsdio_src/aic8800_bsp/aicsdio.c"

aic_src=$aic_work/src/SDIO/driver_fw/driver/aic8800
make -j "${JOBS:-8}" -C "$work" M="$aic_src" \
    ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu- \
    CONFIG_PLATFORM_UBUNTU=y CONFIG_USE_FW_REQUEST=n modules

mkdir -p "$release/modules" "$release/firmware/aic8800_fw/SDIO"
for mod in aic8800_bsp/aic8800_bsp.ko aic8800_fdrv/aic8800_fdrv.ko aic8800_btlpm/aic8800_btlpm.ko; do
    test -s "$aic_src/$mod"
    aarch64-linux-gnu-strip --strip-debug -o "$release/modules/${mod##*/}" "$aic_src/$mod"
    test -s "$release/modules/${mod##*/}"
done

fw_src=$aic_work/src/SDIO/driver_fw/fw
rm -rf "$release/firmware/aic8800_fw/SDIO"
mkdir -p "$release/firmware/aic8800_fw/SDIO"
for dir in aic8800 aic8800D80 aic8800D80N aic8800DC; do
    cp -a "$fw_src/$dir" "$release/firmware/aic8800_fw/SDIO/"
done
test -s "$release/firmware/aic8800_fw/SDIO/aic8800D80/fmacfw_8800d80_u02.bin"
test -s "$release/firmware/aic8800_fw/SDIO/aic8800D80N/fmacfw_calib_8800d80n_u02.bin"

install -m 644 arch/arm64/boot/Image.gz arch/arm64/boot/dts/amlogic/meson-axg-cmcc-s1.dtb .config include/config/kernel.release "$release/"

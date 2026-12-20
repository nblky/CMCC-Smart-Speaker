#!/bin/sh
set -eu
board=/project/boards/cmcc-s1
sources=/project/.cache/sources
release=/out
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
lock=/project/tools/sources.lock
case "${1:-}" in speaker-os|speaker-os-virt|speaker-os-trial) lock=$board/speaker-os/kernel.lock ;; esac
archive=$(awk '$2 ~ /^linux-[0-9]/ {print $2}' "$lock")
tar -xJf "$sources/$archive" --strip-components=1 -C "$work"
cd "$work"
patch -p1 < "$board/linux/meson-nand-cmcc-s1.patch"
patch -p1 < "$board/linux/cmcc-s1-audio-wifi.patch"
patch -p1 < "$board/linux/cmcc-s1-adc-keys.patch"
patch -p1 < "$board/linux/scpi-cpufreq-opp.patch"
patch -p1 < "$board/linux/scpi-thermal.patch"
patch -p1 < "$board/linux/scpi-s1-cooling.patch"
sh /project/boards/common/install-rtl8723ds.sh "$board/linux"
patch -F0 -p1 < "$board/linux/rtw88-h2c.patch"
cp "$board/linux/cmcc-s1-reset.c" drivers/firmware/
printf '\nobj-y += cmcc-s1-reset.o\n' >> drivers/firmware/Makefile
cp "$board"/linux/*.dts arch/arm64/boot/dts/amlogic/
cp "$board/linux/cmcc_s1_audio_defconfig" arch/arm64/configs/
mkdir -p cmcc-s1-firmware/rtw88 cmcc-s1-firmware/rtl_bt
cp /project/boards/common/rtl8723ds-overlay/lib/firmware/rtw88/rtw8723d_fw.bin cmcc-s1-firmware/rtw88/
for file in regulatory.db regulatory.db.p7s; do
    tar -xOJf "$sources/wireless-regdb-2026.05.30.tar.xz" "wireless-regdb-2026.05.30/$file" > "cmcc-s1-firmware/$file"
done
# 0xaa6c133b returns the first ACL handle for a second phone's key-size
# query, leaving its encrypted L2CAP requests queued indefinitely.
cp "$sources/rtl8723ds-fw-aa9937de.bin" cmcc-s1-firmware/rtl_bt/rtl8723ds_fw.bin
# Both S1 factory configs use 0x5002 (2 Mbaud) and RTS/CTS on UART A.
cp "$board/linux/rtl8723ds-2m-rtscts.bin" cmcc-s1-firmware/rtl_bt/rtl8723ds_config.bin
if [ "${1:-}" = radio-ram ]; then
    release=/diag/kernel
    patch -F0 -p1 < "$board/linux/h5-diagnostics.patch"
fi
if [ "${1:-}" = migration ]; then
    cp "$board/migration/recovery-window.h" drivers/mtd/parsers/cmcc-recovery-window.h
    patch -F0 -p1 < "$board/migration/ofpart.patch"
fi
export ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu-
make cmcc_s1_audio_defconfig
if [ "$lock" = "$board/speaker-os/kernel.lock" ]; then
    sh "$board/speaker-os/kernel.sh"
    if [ "$1" = speaker-os-trial ]; then
        # The trial kernel never probes the NAND controller, even if U-Boot
        # substitutes its own DTB. Do not put device radio IDs into the image.
        cp "$board/dvfs/ram-radio.c" drivers/firmware/cmcc-factory.c
        scripts/config -d MTD_NAND_MESON -d MTD_NAND_NANDSIM -d MTD_UBI -d UBIFS_FS \
            --set-str LOCALVERSION '-cmcc-s1-trial'
        make olddefconfig
    fi
    if [ "$1" = speaker-os-virt ]; then
        # A separate, test-only Image. Neither its name nor its config is used by the board packer.
        scripts/config -e ARCH_VIRT -e SERIAL_AMBA_PL011 -e SERIAL_AMBA_PL011_CONSOLE \
            -e VIRTIO_MENU -e VIRTIO_MMIO -e VIRTIO_BLK -e MTD_NAND_NANDSIM \
            -e SND_DRIVERS -e SND_DUMMY -e INPUT_UINPUT \
            --set-str LOCALVERSION '-cmcc-s1-virt'
        make olddefconfig
    fi
    sh "$board/speaker-os/kernel.sh" check .config "$1"
    if [ "$1" != speaker-os-virt ] && [ "${CMCC_DUAL_RADIO:-0}" = 1 ]; then
        sh "$board/speaker-os/radio/configure.sh"
        sh "$board/speaker-os/kernel.sh" check .config "$1-radio"
    fi
    if [ "$1" = speaker-os-virt ]; then
        make -j "${JOBS:-8}" Image
        install -m644 arch/arm64/boot/Image .config include/config/kernel.release /out/
        exit 0
    fi
else
    sh /project/boards/common/kernel-profile.sh
fi
grep -qx CONFIG_PSTORE_RAM=y .config
grep -qx 'CONFIG_USB_CONFIGFS_NCM=y' .config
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
make -j "${JOBS:-8}" ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu- Image.gz amlogic/meson-axg-cmcc-s1.dtb
mkdir -p "$release"
install -m 644 arch/arm64/boot/Image.gz arch/arm64/boot/dts/amlogic/meson-axg-cmcc-s1.dtb .config include/config/kernel.release "$release/"
if [ "${CMCC_DUAL_RADIO:-0}" = 1 ] && { [ "${1:-}" = speaker-os ] || [ "${1:-}" = speaker-os-trial ]; }; then
    make -j "${JOBS:-8}" modules
    sh "$board/speaker-os/radio/build.sh" "$release"
fi

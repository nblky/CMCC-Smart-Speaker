#!/bin/sh
set -eu
board=/project/boards/cmcc-sl1
nand=$board/firmware/nand
cache=/project/.cache/sl1-bsp
dest=/out
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT
cd "$src"
archive=$(awk '$2 ~ /^linux-[0-9]/ {print $2}' /project/tools/sources.lock)
tar -xJf "/project/.cache/sources/$archive" --strip-components=1
for patch in mt8167 conn-trace mt8516-auddiv mt8516-thermal mt8516-cpufreq mt8516-socinfo; do
    if [ "$patch" = conn-trace ] && [ "${PROFILE:-dev}" = stable ]; then continue; fi
    patch -p1 < "$nand/linux-7.3-$patch.patch"
done
soc=drivers/soc/mediatek
cp "$nand"/sl1-wifi-probe.c "$nand"/sl1-bt*.[ch] "$nand"/sl1-wlan*.[ch] "$soc/"
cat >> "$soc/Makefile" <<'KBUILD'

obj-y += sl1-wifi-probe.o gen2/
CFLAGS_sl1-wifi-probe.o += -DSL1_ENABLE_SPM_REGWR
obj-m += sl1_radio.o
sl1_radio-y := sl1-btif-probe.o sl1-wlan-boot.o sl1-bt-hci.o
CFLAGS_sl1-btif-probe.o += -DSL1_ENABLE_HCI
KBUILD
mkdir "$soc/gen2"
tar xf "$cache/gen2.tar" -C "$soc/gen2"
for patch in gen2-linux-7.3 gen2-softap gen2-setup-scan; do
    patch -d "$soc/gen2" -p1 < "$nand/$patch.patch"
done
cp "$nand/sl1-wlan-boot.h" "$soc/gen2/"

audio=sound/soc/mediatek
lidar=lidar-mainline-b4632ac02a9efc5a4104a2ab6a8ace1bf483d90e/lidar-linux
tar xzf "$cache/lidar-b4632ac.tar.gz" "$lidar/$audio"
mkdir -p "$audio/mt8516"
cp "$lidar/$audio/mt8516"/mt8516-afe-*.[ch] "$lidar/$audio/mt8516/mt8516-reg.h" "$audio/mt8516/"
sed '/# machine driver/,$d' "$lidar/$audio/mt8516/Makefile" > "$audio/mt8516/Makefile"
sed -n '/^config SND_SOC_MT8516$/,/^config SND_SOC_MT8516_AMAZON_LIDAR$/{ /^config SND_SOC_MT8516_AMAZON_LIDAR$/!p; }' "$lidar/$audio/Kconfig" >> "$audio/Kconfig"
echo 'obj-$(CONFIG_SND_SOC_MT8516) += mt8516/' >> "$audio/Makefile"
patch -d "$audio/mt8516" -p1 < "$nand/lidar-mt8516-adda.patch"
cp "$nand/mt8516-adda.c" "$nand/sl1-es7210.c" "$nand/sl1-sound.c" "$audio/mt8516/"
cat >> "$audio/mt8516/Makefile" <<'KBUILD'
snd-soc-mt8516-afe-y += mt8516-adda.o
obj-$(CONFIG_SND_SOC_MT8516) += sl1-es7210.o sl1-sound.o
KBUILD
dt=arch/arm64/boot/dts/mediatek/mt8516-cmcc-sl1.dts
{
    cat "$board/mainline/mt8516-cmcc-sl1.dts"
    sed '/^#include "mt8516-cmcc-sl1.dts"$/d' "$nand/mt8516-cmcc-sl1-nand.dts"
    for part in cpu-thermal cpu-freq socinfo board-io mic-i2c-probe pwm-leds mt8516-afe conn-domain; do
        cat "$nand/sl1-$part.dtsi"
    done
    sed 's/SL1_ADC_BUS/sl1_mic_gpio_bus/' "$nand/sl1-mic-array.dtsi"
    cat "$nand/usrdata-bootlog.dtsi" "$board/linux/buildroot.dtsi"
} > "$dt"
export ARCH=arm64 CROSS_COMPILE=aarch64-linux-gnu-
cp "$board/linux/base.config" .config
sh /project/boards/common/kernel-profile.sh
for symbol in COMPAT COMPAT_32BIT_TIME MTD_UBI_BLOCK SQUASHFS_XZ DEVTMPFS_MOUNT MEDIATEK_WATCHDOG WATCHDOG_HANDLE_BOOT_ENABLED; do
    grep -Fx "CONFIG_$symbol=y" .config
done
grep -Fx CONFIG_WATCHDOG_OPEN_TIMEOUT=60 .config
set -- MTK_PLATFORM=mt8167 CONFIG_ARCH_MT8167=y CONFIG_MTK_COMBO_WIFI=m
make -j "${JOBS:-8}" "$@" Image.gz mediatek/mt8516-cmcc-sl1.dtb modules
mkdir -p "$dest"
install -m 0644 include/config/kernel.release "$dest/kernel.release"
stage=$(mktemp -d "$dest/modules.XXXXXX")
for object in $(cat modules.order); do
    ko=${object%.o}.ko
    aarch64-linux-gnu-strip -o "$stage/${ko##*/}" --strip-debug "$ko"
done
test -s "$stage/wlan_gen2.ko"
install -m 0644 arch/arm64/boot/Image.gz "${dt%.dts}.dtb" .config "$dest"
rm -rf "$dest/modules"
mv "$stage" "$dest/modules"

#!/bin/sh
set -eu
# In the native arm64 builder, mount this source at /project and Linux at /work/linux-6.12.30.
export ARCH=arm64
export KBUILD_BUILD_USER=cmcc KBUILD_BUILD_HOST=sl1 SOURCE_DATE_EPOCH=1747872000
export KBUILD_BUILD_TIMESTAMP='2025-05-22 00:00:00 UTC'
cd /work/linux-6.12.30
gcc -Os -Wall -Wextra -static -s -o /work/init /project/init.c
cat > /work/initramfs.list <<'LIST'
dir /dev 0755 0 0
nod /dev/console 0600 0 0 c 5 1
dir /proc 0755 0 0
dir /sys 0755 0 0
file /init /work/init 0755 0 0
LIST
cp /project/mt8516-cmcc-sl1.dts arch/arm64/boot/dts/mediatek/
mkdir -p /work/build /output
make O=/work/build KCONFIG_ALLCONFIG=/project/probe.config allnoconfig
for flag in ARCH_MEDIATEK COMMON_CLK_MT8516 MFD_SYSCON PINCTRL_MT8516 USB_MUSB_MEDIATEK PHY_MTK_TPHY USB_CONFIGFS_ACM SERIAL_AMBA_PL011_CONSOLE BINFMT_ELF DEVTMPFS BLK_DEV_INITRD; do
    grep -qx "CONFIG_${flag}=y" /work/build/.config || { echo "Missing CONFIG_${flag}" >&2; exit 1; }
done
make -j"$(nproc)" O=/work/build Image mediatek/mt8516-cmcc-sl1.dtb
cp /work/build/arch/arm64/boot/Image /output/Image
cp /work/build/arch/arm64/boot/dts/mediatek/mt8516-cmcc-sl1.dtb /output/cmcc-sl1.dtb
cp /work/build/.config /output/kernel.config
cd /output
sh /project/pack-kernel-lz4.sh Image Image.lz4
cp /project/probe.its .
mkimage -f probe.its cmcc-sl1-usb.itb
test "$(wc -c < cmcc-sl1-usb.itb)" -le 6029312

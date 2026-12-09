#!/bin/sh
# Run inside the existing kernel builder with the project at /project and output at /out.
set -eu
export ARCH=arm64 KBUILD_BUILD_USER=cmcc KBUILD_BUILD_HOST=sl1
cd /work/linux-6.12.30
build=/work/cmcc-usb-log
mkdir -p "$build"
gcc -Os -static -s -Wall -Wextra /project/firmware/usb-log/init.c -o "$build/diagnostic-init"
cat > "$build/ramfs.list" <<LIST
dir /dev 0755 0 0
nod /dev/console 0600 0 0 c 5 1
nod /dev/kmsg 0600 0 0 c 1 11
file /init $build/diagnostic-init 0755 0 0
LIST
cp /project/mainline/probe.config "$build/fragment"
scripts/config --file "$build/fragment" --set-str INITRAMFS_SOURCE "$build/ramfs.list" \
    --set-str LOCALVERSION '-cmcc-sl1-usblog' -e MODULES -m USB_DUMMY_HCD -e USB_ACM \
    -e BINFMT_SCRIPT -d USB_CONFIGFS -e USB_G_SERIAL -e U_SERIAL_CONSOLE -e PRINTK_TIME
cp /project/mainline/mt8516-cmcc-sl1.dts arch/arm64/boot/dts/mediatek/
make O="$build" KCONFIG_ALLCONFIG="$build/fragment" allnoconfig
for flag in USB_G_SERIAL U_SERIAL_CONSOLE USB_MUSB_MEDIATEK PHY_MTK_TPHY USB_ACM; do
    grep -qx "CONFIG_$flag=y" "$build/.config"
done
grep -qx 'CONFIG_USB_DUMMY_HCD=m' "$build/.config"
make -j"$(nproc)" O="$build" Image mediatek/mt8516-cmcc-sl1.dtb modules
cp "$build/.config" /out/kernel.config
cp "$build/arch/arm64/boot/Image" /out/Image
cp "$build/arch/arm64/boot/dts/mediatek/mt8516-cmcc-sl1.dtb" /out/cmcc-sl1.dtb
# Only the simulator's external initramfs loads this module.
cp "$build/drivers/usb/gadget/udc/dummy_hcd.ko" /out/
cd /out
fdtput -t s cmcc-sl1.dtb /chosen bootargs 'console=ttyGS0 loglevel=8 rdinit=/init clk_ignore_unused g_serial.iSerialNumber=CMCC-SL1-USBLOG'
sh /project/mainline/pack-kernel-lz4.sh Image Image.lz4
sed -e 's/CMCC SL1 mainline USB boot probe/CMCC SL1 kernel USB log/' -e 's/Linux 6.12.30 with USB reporting initramfs/Linux 6.12.30 kernel USB console/' /project/mainline/probe.its > usblog.its
mkimage -f usblog.its BOOTIMG1-usb-log.itb
test "$(wc -c < BOOTIMG1-usb-log.itb)" -le 6029312
sha256sum BOOTIMG1-usb-log.itb > SHA256SUMS

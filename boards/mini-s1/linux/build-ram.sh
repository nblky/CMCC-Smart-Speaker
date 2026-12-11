#!/bin/sh
set -eu

board=/project/boards/mini-s1/linux
sources=/project/.cache/sources
cross=mipsel-linux-gnu-
export ARCH=mips CROSS_COMPILE="$cross"
jobs=${JOBS:-8}
kernel_archive=$(awk '$2 ~ /^linux-[0-9]/ {print $2}' /project/tools/sources.lock)
busybox_archive=$(awk '$2 ~ /^busybox-[0-9]/ {print $2}' "$board/../busybox.lock")

mkdir -p /work/kernel /work/busybox
tar -xf "$sources/$kernel_archive" --strip-components=1 -C /work/kernel
tar -xf "$sources/$busybox_archive" --strip-components=1 -C /work/busybox

cd /work/busybox
make ARCH=mips allnoconfig
for option in STATIC ASH SH_IS_ASH CAT DD DMESG ECHO LS MKDIR MOUNT SHA256SUM SLEEP UBIATTACH UMOUNT UNAME; do
	sed -i "s/^# CONFIG_${option} is not set$/CONFIG_${option}=y/" .config
done
yes '' | make ARCH=mips oldconfig > /dev/null
make -j "$jobs" ARCH=mips CROSS_COMPILE="$cross"
install -m 755 busybox /work/busybox-mipsel

cat > /work/initramfs.list <<LIST
dir /bin 0755 0 0
dir /dev 0755 0 0
dir /proc 0755 0 0
dir /sys 0755 0 0
nod /dev/console 0600 0 0 c 5 1
file /init $board/ram-init.sh 0755 0 0
file /bin/busybox /work/busybox-mipsel 0755 0 0
LIST
for applet in cat dd dmesg echo ls mkdir mount sha256sum sh sleep ubiattach umount uname; do
	echo "slink /bin/$applet busybox 0777 0 0" >> /work/initramfs.list
done

cd /work/kernel
cp "$board/minis1-box-v2.dts" arch/mips/boot/dts/ingenic/
cp "$board/spi-ingenic-sfc.c" drivers/spi/
printf '\nobj-$(CONFIG_SPI_MEM) += spi-ingenic-sfc.o\n' >> drivers/spi/Makefile
KCONFIG_ALLCONFIG="$board/ram.config" make allnoconfig
for option in BLK_DEV_INITRD INGENIC_CGU_X1830 INGENIC_IRQ INGENIC_SYSOST PINCTRL_INGENIC \
	MIPS_RAW_APPENDED_DTB PHY_INGENIC_USB USB_DWC2_PERIPHERAL USB_G_SERIAL U_SERIAL_CONSOLE \
	SPI_MEM MTD_OF_PARTS MTD_SPI_NAND MTD_UBI UBIFS_FS UBIFS_FS_LZO UBIFS_FS_ZLIB; do
	if ! grep -qx "CONFIG_${option}=y" .config; then
		echo "Required kernel configuration CONFIG_${option}=y was not selected" >&2
		exit 1
	fi
done
make -j "$jobs" vmlinuz.bin ingenic/minis1-box-v2.dtb

boot=arch/mips/boot
cat "$boot/vmlinuz.bin" "$boot/dts/ingenic/minis1-box-v2.dtb" > /work/minis1-ram.bin
mkimage -A mips -O linux -T kernel -C none -a 0x81f00000 -e 0x81f00000 \
	-n "MINI-S1 $(make -s kernelrelease) RAM" -d /work/minis1-ram.bin /work/minis1-ram.uImage
install -m 644 /work/minis1-ram.uImage /work/minis1-ram.bin \
	"$boot/dts/ingenic/minis1-box-v2.dtb" .config /out/

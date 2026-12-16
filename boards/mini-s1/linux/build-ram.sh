#!/bin/sh
set -eu

board=/project/boards/mini-s1/linux
sources=/project/.cache/sources
cross=mipsel-linux-gnu-
export ARCH=mips CROSS_COMPILE="$cross"
jobs=${JOBS:-8}
rootfs=${1:-}
dtb=minis1-box-v2
image=minis1-ram
description=RAM
config="$board/ram.config"
required="USB_G_SERIAL U_SERIAL_CONSOLE"
kernel_archive=$(awk '$2 ~ /^linux-[0-9]/ {print $2}' /project/tools/sources.lock)

mkdir -p /work/kernel
tar -xf "$sources/$kernel_archive" --strip-components=1 -C /work/kernel
case "$rootfs" in
	--windows-recovery) rootfs=--recovery ;;
	--windows-installer) rootfs=--installer ;;
esac
if [ "$rootfs" = --recovery ] || [ "$rootfs" = --installer ]; then
	dtb=minis1-recovery
	image=minis1-recovery
	description=Recovery
	if [ "$rootfs" = --installer ]; then
		dtb=minis1-installer
		image=minis1-installer
		description=Installer
	fi
	test -s "$2"
	test -n "$3"
	config=/work/recovery.config
	sed '/^CONFIG_INITRAMFS_SOURCE=/d; /^CONFIG_USB_G_SERIAL=/d' "$board/ram.config" > "$config"
	cat >> "$config" <<'KCONFIG'
CONFIG_NET=y
CONFIG_UNIX=y
CONFIG_COMPAT_32BIT_TIME=y
CONFIG_PACKET=y
CONFIG_INET=y
CONFIG_NETDEVICES=y
CONFIG_USB_CONFIGFS=y
CONFIG_USB_CONFIGFS_ACM=y
CONFIG_USB_CONFIGFS_ECM=y
CONFIG_USB_CONFIGFS_NCM=y
CONFIG_RD_GZIP=y
CONFIG_HIGH_RES_TIMERS=y
KCONFIG
	printf 'CONFIG_INITRAMFS_SOURCE="%s"\n' "$2" >> "$config"
	required="USB_CONFIGFS_ACM USB_CONFIGFS_ECM USB_CONFIGFS_NCM INET PACKET COMPAT_32BIT_TIME HIGH_RES_TIMERS RD_GZIP"
elif [ -n "$rootfs" ]; then
	# Keep the diagnostics image as a separate target with the legacy serial gadget.
	config=/work/buildroot-ram.config
	sed '/^CONFIG_INITRAMFS_SOURCE=/d; /^CONFIG_USB_G_SERIAL=/d' "$board/ram.config" > "$config"
	cat "$board/buildroot-ram.config" >> "$config"
	required="USB_CONFIGFS_ACM USB_CONFIGFS_ECM USB_CONFIGFS_NCM INET IPV6 PACKET SYSVIPC MMC_JZ4740 PWRSEQ_SIMPLE REGULATOR_FIXED_VOLTAGE RTW88_8723DS"
	required="$required RFKILL SERIAL_DEV_BUS SERIAL_DEV_CTRL_TTYPORT BT_BREDR BT_LE BT_HCIUART_RTL"
	required="$required X1830_MXU2 CPUFREQ_DT CPU_FREQ_DEFAULT_GOV_ONDEMAND SND_VERBOSE_PROCFS SND_SOC SND_SOC_DMIC SND_SIMPLE_CARD SND_JZ4740_SOC_I2S"
	if [ "$rootfs" = --nand-kernel ]; then
		dtb=minis1-nand
		image=minis1-nand
		description=NAND
		# HCI UART probes while UBI is still attaching the NAND root filesystem.
		firmware_root=/work/firmware-root
		"$board/../install-rootfs.sh" "$firmware_root"
		install -D -m 0644 \
			/project/boards/common/rtl8723ds-overlay/lib/firmware/rtw88/rtw8723d_fw.bin \
			"$firmware_root/lib/firmware/rtw88/rtw8723d_fw.bin"
		sed -i '/^CONFIG_EXTRA_FIRMWARE=/d; /^CONFIG_EXTRA_FIRMWARE_DIR=/d' "$config"
		# SPI-NAND status polls sleep for microseconds. Keep them off the 100 Hz tick.
		cat >> "$config" <<'KCONFIG'
CONFIG_EXTRA_FIRMWARE="rtw88/rtw8723d_fw.bin rtl_bt/rtl8723ds_fw.bin rtl_bt/rtl8723ds_config.bin"
CONFIG_EXTRA_FIRMWARE_DIR="/work/firmware-root/lib/firmware"
CONFIG_HIGH_RES_TIMERS=y
CONFIG_DEVTMPFS_MOUNT=y
KCONFIG
		required="$required HIGH_RES_TIMERS DEVTMPFS_MOUNT"
	else
		test -s "$rootfs"
		printf 'CONFIG_INITRAMFS_SOURCE="%s"\n' "$rootfs" >> "$config"
		required="$required INITRAMFS_COMPRESSION_XZ"
	fi
else
	busybox_archive=$(awk '$2 ~ /^busybox-[0-9]/ {print $2}' "$board/../busybox.lock")
	mkdir -p /work/busybox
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
fi

cd /work/kernel
patch -p1 < "$board/x1830-audio.patch"
patch -p1 < "$board/x1830-mxu2.patch"
sh /project/boards/common/install-rtl8723ds.sh "$board"
cp "$board/x1830-mxu2.c" "$board/x1830-mxu2-regs.S" arch/mips/kernel/
printf '\nobj-$(CONFIG_X1830_MXU2) += x1830-mxu2.o x1830-mxu2-regs.o\n' >> arch/mips/kernel/Makefile
cp "$board/minis1-cpufreq.c" drivers/cpufreq/
printf '\nobj-$(CONFIG_CPUFREQ_DT) += minis1-cpufreq.o\n' >> drivers/cpufreq/Makefile
cp "$board/x1830-codec.c" sound/soc/codecs/
printf '\nobj-$(CONFIG_SND_SOC) += x1830-codec.o\n' >> sound/soc/codecs/Makefile
cp "$board/x1830-dmic.c" sound/soc/jz4740/
printf '\nobj-$(CONFIG_SND_SOC_DMIC) += x1830-dmic.o\n' >> sound/soc/jz4740/Makefile
cp "$board/minis1-restart.c" drivers/power/reset/
printf '\nobj-$(CONFIG_MFD_SYSCON) += minis1-restart.o\n' >> drivers/power/reset/Makefile
cp "$board/minis1-box-v2.dts" arch/mips/boot/dts/ingenic/
cp "$board/minis1-nand.dts" arch/mips/boot/dts/ingenic/
cp "$board/minis1-recovery.dts" "$board/minis1-installer.dts" arch/mips/boot/dts/ingenic/
cp "$board/spi-ingenic-sfc.c" drivers/spi/
printf '\nobj-$(CONFIG_SPI_MEM) += spi-ingenic-sfc.o\n' >> drivers/spi/Makefile
cp "$board/pwm-minis1.c" drivers/pwm/
printf '\nobj-$(CONFIG_PWM) += pwm-minis1.o\n' >> drivers/pwm/Makefile
cp "$board/minis1-touch.c" drivers/input/
printf '\nobj-$(CONFIG_INPUT_MINIS1_TOUCH) += minis1-touch.o\n' >> drivers/input/Makefile
cat >> drivers/input/Kconfig <<'KCONFIG'

config INPUT_MINIS1_TOUCH
	bool "CMCC-MINI S1I touch keys"
	depends on INPUT && I2C && GPIOLIB
	select REGMAP_I2C
KCONFIG
KCONFIG_ALLCONFIG="$config" make allnoconfig
case "$description" in
	NAND|RAM) sh /project/boards/common/kernel-profile.sh ;;
esac
for option in BLK_DEV_INITRD INGENIC_CGU_X1830 INGENIC_IRQ INGENIC_SYSOST PINCTRL_INGENIC \
	MIPS_RAW_APPENDED_DTB PHY_INGENIC_USB USB_DWC2_PERIPHERAL \
	SPI_MEM MTD_OF_PARTS MTD_SPI_NAND MTD_UBI UBIFS_FS UBIFS_FS_LZO UBIFS_FS_ZLIB \
	INPUT_EVDEV INPUT_MINIS1_TOUCH I2C_GPIO PWM LEDS_PWM MFD_SYSCON POWER_RESET $required; do
	if ! grep -qx "CONFIG_${option}=y" .config; then
		echo "Required kernel configuration CONFIG_${option}=y was not selected" >&2
		exit 1
	fi
done
make -j "$jobs" vmlinuz.bin "ingenic/$dtb.dtb"

boot=arch/mips/boot
cat "$boot/vmlinuz.bin" "$boot/dts/ingenic/$dtb.dtb" > "/work/$image.bin"
name="MINI-S1I $(make -s kernelrelease) $description"
if [ "$description" = Recovery ]; then name=$3; fi
mkimage -A mips -O linux -T kernel -C none -a 0x81f00000 -e 0x81f00000 \
	-n "$name" -d "/work/$image.bin" "/work/$image.uImage"
if [ "$description" = NAND ] && [ "$(wc -c < "/work/$image.uImage")" -gt $((8 * 1024 * 1024)) ]; then
	echo "CMCC-MINI S1I kernel exceeds its 8 MiB NAND partition" >&2
	exit 1
fi
if [ "$description" = Recovery ] && [ "$(wc -c < "/work/$image.uImage")" -gt $((16 * 1024 * 1024)) ]; then
	echo "CMCC-MINI S1I recovery exceeds its 16 MiB NAND partition" >&2
	exit 1
fi
if [ "$description" = Installer ] && [ "$(wc -c < "/work/$image.bin")" -gt $((16 * 1024 * 1024)) ]; then
	echo "CMCC-MINI S1I installer exceeds the BootROM RAM image limit" >&2
	exit 1
fi
install -m 644 "/work/$image.uImage" "/work/$image.bin" \
	"$boot/dts/ingenic/$dtb.dtb" .config include/config/kernel.release /out/

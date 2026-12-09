#!/bin/sh
# Native arm64 Linux kernel builder. See firmware/README.md for mounts.
set -eu
export ARCH=arm64 KBUILD_BUILD_USER=cmcc KBUILD_BUILD_HOST=sl1
export KBUILD_BUILD_TIMESTAMP='2025-05-22 00:00:00 UTC' SOURCE_DATE_EPOCH=1747872000
kernel_version=${CMCC_KERNEL_VERSION:-6.12.30}
cd "/work/linux-$kernel_version"
cp /project/mainline/mt8516-cmcc-sl1.dts arch/arm64/boot/dts/mediatek/
build=/work/cmcc-custom1-$kernel_version
mkdir -p "$build"
cp /project/mainline/probe.config "$build/fragment"
scripts/config --file "$build/fragment" --set-str LOCALVERSION '-cmcc-sl1-custom1' \
    --set-str INITRAMFS_SOURCE /out/rootfs.cpio -e BINFMT_SCRIPT -e UNIX98_PTYS \
    -e TTY -e POSIX_TIMERS -e FUTEX -e TMPFS -e SHMEM -e FILE_LOCKING -e MEMBARRIER
make O="$build" KCONFIG_ALLCONFIG="$build/fragment" allnoconfig
for flag in ARCH_MEDIATEK COMMON_CLK_MT8516 MFD_SYSCON PINCTRL_MT8516 USB_MUSB_MEDIATEK PHY_MTK_TPHY USB_CONFIGFS_ACM SERIAL_AMBA_PL011_CONSOLE BINFMT_SCRIPT TMPFS DEVTMPFS; do
    grep -qx "CONFIG_${flag}=y" "$build/.config" || { echo "Missing CONFIG_$flag" >&2; exit 1; }
done
make -j"$(nproc)" O="$build" Image mediatek/mt8516-cmcc-sl1.dtb
cp "$build/arch/arm64/boot/Image" /out/Image
cp "$build/arch/arm64/boot/dts/mediatek/mt8516-cmcc-sl1.dtb" /out/cmcc-sl1.dtb
cp "$build/.config" /out/kernel.config
cp "$build/include/config/kernel.release" /out/kernel.release
cd /out
sh /project/mainline/pack-kernel-lz4.sh Image Image.lz4
kernel_release=$(cat kernel.release)
sed -e 's/CMCC SL1 mainline USB boot probe/CMCC SL1 custom Linux 1/' \
    -e "s/Linux 6.12.30 with USB reporting initramfs/Linux $kernel_release with BusyBox RAM root/" \
    /project/mainline/probe.its > custom.its
mkimage -f custom.its BOOTIMG1-custom.itb
test "$(wc -c < BOOTIMG1-custom.itb)" -le 6029312

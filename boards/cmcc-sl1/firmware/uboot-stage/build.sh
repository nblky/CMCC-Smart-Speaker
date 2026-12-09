#!/bin/sh
# Run in the U-Boot builder with /work/src, /project and /out mounted.
set -eu

src=/tmp/uboot-source
build=/tmp/uboot-build
cp -a /work/src "$src"
cd "$src"
cp /project/firmware/uboot-stage/mt8516-cmcc-sl1-stage.dts arch/arm/dts/
cp /project/firmware/uboot-stage/ram-boot.c arch/arm/mach-mediatek/mt8516/
printf '\nobj-y += ram-boot.o\n' >> arch/arm/mach-mediatek/mt8516/Makefile
sed -i '/} else if (memcmp(value, fit_value, value_len) != 0) {/a\
\t\tputs("\\nCalculated hash: ");\
\t\tfor (int i = 0; i < value_len; i++)\
\t\t\tprintf("%02x", value[i]);\
\t\tprintf("\\n");
' boot/image-fit.c

# U-Boot's Linux Image header options are hidden Kconfig symbols.
# Select them for this local MT8516 build to match the kernel entry format.
sed -i '/^config TARGET_MT8516$/,+2 { /select ARM64/a\
\tselect LINUX_KERNEL_IMAGE_HEADER
}' arch/arm/mach-mediatek/Kconfig
sed -i '/^config LNX_KRNL_IMG_TEXT_OFFSET_BASE$/,+2 { /depends on LINUX_KERNEL_IMAGE_HEADER/a\
\tdefault 0x40000000 if TARGET_MT8516
}' arch/arm/Kconfig
sed -i '/^#define BOOT_TARGET_DEVICES(func)/,+1c\#define BOOT_TARGET_DEVICES(func)' include/configs/mt8516.h
if [ "${CMCC_UBOOT_DDR_UNCACHED:-0}" = 1 ]; then
    mediatek_init=arch/arm/mach-mediatek/mt8516/init.c
    grep -Fq 'PTE_BLOCK_MEMTYPE(MT_NORMAL)' "$mediatek_init"
    sed -i 's/PTE_BLOCK_MEMTYPE(MT_NORMAL)/PTE_BLOCK_MEMTYPE(MT_NORMAL_NC)/' "$mediatek_init"
fi

# The standalone SPL enters U-Boot before the GIC has been initialized.
if [ "${CMCC_UBOOT_ARMPLL_747:-0}" = 1 ]; then
    test "${CMCC_UBOOT_STANDALONE:-0}" = 1
fi
if [ "${CMCC_UBOOT_STANDALONE:-0}" = 1 ]; then
    sed -i '/^config TARGET_MT8516$/,+3 { /select ARM64/a\
\tselect GICV2
}' arch/arm/mach-mediatek/Kconfig
    sed -i '/^#define __MT8516_H$/a\
#define GICD_BASE 0x10310000\n#define GICC_BASE 0x10320000
' include/configs/mt8516.h
    cp /project/firmware/uboot-stage/cmcc-sl1.c board/mediatek/mt8516/mt8516_pumpkin.c
    if [ "${CMCC_UBOOT_ARMPLL_747:-0}" = 1 ]; then
        printf '\nCFLAGS_mt8516_pumpkin.o += -DCMCC_SL1_ARMPLL_747\n' >> board/mediatek/mt8516/Makefile
    fi
    if [ "${CMCC_UBOOT_WLAN_IRQ:-0}" = 1 ]; then
        printf '\nCFLAGS_mt8516_pumpkin.o += -DCMCC_SL1_WLAN_IRQ\n' >> board/mediatek/mt8516/Makefile
    fi
    if [ "${CMCC_UBOOT_AUDIO_IRQ:-0}" = 1 ]; then
        printf '\nCFLAGS_mt8516_pumpkin.o += -DCMCC_SL1_AUDIO_IRQ\n' >> board/mediatek/mt8516/Makefile
    fi
fi

if [ "${CMCC_UBOOT_NAND:-0}" = 1 ]; then
    test "${CMCC_UBOOT_STANDALONE:-0}" = 1
    nand_dir=arch/arm/mach-mediatek/mt8516
    cp /project/firmware/uboot-stage/nand-read.c /project/firmware/uboot-stage/nand-read.h "$nand_dir/"
    printf '\nobj-y += nand-read.o\nccflags-y += -DCMCC_SL1_NAND\n' >> "$nand_dir/Makefile"
    printf '\nCFLAGS_mt8516_pumpkin.o += -DCMCC_SL1_NAND\n' >> board/mediatek/mt8516/Makefile
    python3 - /project/tools "$nand_dir/nand-masks.inc" <<'PY_MASKS'
import sys
from pathlib import Path

sys.path.insert(0, sys.argv[1])
from vendor.descramble import SECTOR_RAW_SIZE, build_sector_masks

with Path(sys.argv[2]).open("w") as output:
    for mask in build_sector_masks():
        data = mask.to_bytes(SECTOR_RAW_SIZE, "little")
        output.write("\t{\n")
        for start in range(0, len(data), 12):
            output.write("\t\t" + ", ".join(f"0x{byte:02x}" for byte in data[start:start + 12]) + ",\n")
        output.write("\t},\n")
PY_MASKS
fi

if [ "${CMCC_UBOOT_PSCI:-0}" = 1 ]; then
    test "${CMCC_UBOOT_STANDALONE:-0}" = 1
    psci_dir=arch/arm/mach-mediatek/mt8516
    cp /project/firmware/uboot-stage/sl1-psci* "$psci_dir/"
    printf '\nobj-$(CONFIG_ARMV8_PSCI) += sl1-psci.o sl1-psci-entry.o\n' >> "$psci_dir/Makefile"
fi

export CROSS_COMPILE=aarch64-linux-gnu-
export SOURCE_DATE_EPOCH=1767225600
bootcmd='setenv fastboot.product CMCC_SL1_UBOOT_RAM; setenv fastboot_bootcmd true; fastboot usb 0; if test "${cmcc_linux_go}" = yes; then bootm go; fi'
if [ "${CMCC_UBOOT_AUTOBOOT_SLOT2:-0}" = 1 ]; then
    test "${CMCC_UBOOT_NAND:-0}" = 1
    printf '\nCFLAGS_ram-boot.o += -DCMCC_SL1_AUTOBOOT\n' >> "$nand_dir/Makefile"
    if [ "${CMCC_SL1_AB:-0}" = 1 ]; then
        cp /project/firmware/uboot-stage/ab-boot.inc "$nand_dir/"
        printf '\nccflags-y += -DCMCC_SL1_AB\n' >> "$nand_dir/Makefile"
        bootcmd="boot_ab; $bootcmd"
    else
        bootcmd="boot_slot2; $bootcmd"
    fi
fi
make O="$build" mt8516_pumpkin_defconfig
if [ "${CMCC_UBOOT_AUTOBOOT_SLOT2:-0}" = 1 ]; then
    scripts/config --file "$build/.config" --enable OF_BOARD_SETUP
fi
scripts/config --file "$build/.config" \
    --set-str DEFAULT_DEVICE_TREE mt8516-cmcc-sl1-stage \
    --set-str DEFAULT_FDT_FILE mt8516-cmcc-sl1-stage \
    --set-val TEXT_BASE 0x40080000 --set-val SYS_LOAD_ADDR 0x40800000 \
    --set-val SYS_MALLOC_LEN 0x400000 --set-val BOOTDELAY -2 \
    --set-val FASTBOOT_BUF_ADDR 0x40800000 --set-val FASTBOOT_BUF_SIZE 0x00800000 \
    --set-str BOOTCOMMAND "$bootcmd" \
    --set-str IDENT_STRING ' CMCC_SL1_UBOOT_RAM' \
    --enable CMD_FASTBOOT --enable CMD_BOOTM --enable CMD_BOOTI --enable SHA256 --enable ENV_IS_NOWHERE \
    --enable FASTBOOT_OEM_BOARD --enable CONSOLE_RECORD \
    --disable ENV_IS_IN_MMC --disable FASTBOOT_FLASH --disable MMC --disable MTD \
    --disable CMD_MMC --disable WATCHDOG_AUTOSTART --disable EFI_LOADER --disable NET
if [ "${CMCC_UBOOT_SHA256_CE:-0}" = 1 ]; then
    scripts/config --file "$build/.config" --enable ARMV8_CRYPTO \
        --enable ARMV8_CE_SHA256 --disable ARMV8_CE_SHA1
fi
if [ "${CMCC_UBOOT_LINUX_EL1:-0}" = 1 ]; then
    scripts/config --file "$build/.config" --enable ARMV8_SWITCH_TO_EL1
fi
if [ "${CMCC_UBOOT_PSCI:-0}" = 1 ]; then
    scripts/config --file "$build/.config" --enable EXPERT --enable ARMV8_PSCI \
        --enable ARMV8_SET_SMPEN --disable ARMV8_SPIN_TABLE \
        --set-val ARMV8_PSCI_NR_CPUS 4
fi
if [ "${CMCC_UBOOT_NAND:-0}" = 1 ]; then
    scripts/config --file "$build/.config" --enable BCH --enable BITREVERSE
fi
if [ "${CMCC_UBOOT_LTO:-0}" = 1 ]; then
    scripts/config --file "$build/.config" --enable LTO
fi

make O="$build" olddefconfig
if [ "${CMCC_UBOOT_NAND:-0}" = 1 ]; then
    grep -Fqx CONFIG_BCH=y "$build/.config"
fi
if [ "${CMCC_UBOOT_STANDALONE:-0}" = 1 ]; then
    grep -Fqx CONFIG_GICV2=y "$build/.config"
fi
if [ "${CMCC_UBOOT_SHA256_CE:-0}" = 1 ]; then
    grep -Fqx 'CONFIG_ARMV8_CE_SHA256=y' "$build/.config"
fi
if [ "${CMCC_UBOOT_LINUX_EL1:-0}" = 1 ]; then
    grep -Fqx 'CONFIG_ARMV8_SWITCH_TO_EL1=y' "$build/.config"
fi
if [ "${CMCC_UBOOT_PSCI:-0}" = 1 ]; then
    grep -Fqx 'CONFIG_ARMV8_PSCI=y' "$build/.config"
    grep -Fqx 'CONFIG_ARMV8_PSCI_NR_CPUS=4' "$build/.config"
    grep -Fqx 'CONFIG_ARMV8_SET_SMPEN=y' "$build/.config"
    ! grep -Fqx 'CONFIG_ARMV8_SPIN_TABLE=y' "$build/.config"
fi

for setting in CONFIG_ARM64=y CONFIG_ARM64_CRC32=y CONFIG_LINUX_KERNEL_IMAGE_HEADER=y \
    CONFIG_TEXT_BASE=0x40080000 CONFIG_FASTBOOT_BUF_ADDR=0x40800000 \
    CONFIG_FASTBOOT_BUF_SIZE=0x00800000 \
    CONFIG_USB_MUSB_GADGET=y CONFIG_CMD_FASTBOOT=y CONFIG_CMD_BOOTM=y CONFIG_CMD_BOOTI=y \
    CONFIG_HUSH_PARSER=y \
    CONFIG_SHA256=y CONFIG_FASTBOOT_OEM_BOARD=y CONFIG_CONSOLE_RECORD=y \
    CONFIG_ENV_IS_NOWHERE=y; do
    grep -Fqx "$setting" "$build/.config"
done
! grep -Eq '^CONFIG_(FASTBOOT_FLASH|ENV_IS_IN_MMC|MMC|MTD)=y$' "$build/.config"

make O="$build" -j"${JOBS:-$(nproc)}" u-boot.bin
cp "$build/u-boot.bin" /out/u-boot-cmcc-sl1.bin
cp "$build/dts/dt.dtb" /out/u-boot-cmcc-sl1.dtb
cp "$build/.config" /out/u-boot.config
if [ "${CMCC_UBOOT_PSCI:-0}" = 1 ]; then
    cp "$build/u-boot" "$build/u-boot.map" /out/
fi

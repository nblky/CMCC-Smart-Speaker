#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# A113X, 4x Cortex-A53, 256 MiB, ARM64-only rootfs. Keep XZ RAM boot and GZIP rescue.
set -eu

# ARCH_MESON enables several SoC families by default. The AXG board still
# needs the GXL USB2 PHY and the G12A glue driver for USB management.
trim='COMMON_CLK_GXBB COMMON_CLK_G12A COMMON_CLK_A9_PERIPHERALS COMMON_CLK_A9_AO
    COMMON_CLK_C3_PLL COMMON_CLK_C3_PERIPHERALS COMMON_CLK_S4_PLL COMMON_CLK_S4_PERIPHERALS
    COMMON_CLK_T7_PLL COMMON_CLK_T7_PERIPHERALS PINCTRL_MESON_GXBB PINCTRL_MESON_GXL
    PINCTRL_MESON_G12A PINCTRL_MESON_A1 PINCTRL_MESON_S4 PINCTRL_AMLOGIC_A4
    PINCTRL_AMLOGIC_C3 PINCTRL_AMLOGIC_T7 PHY_MESON8B_USB2 PHY_MESON_G12A_USB2
    PHY_MESON_G12A_USB3_PCIE PHY_MESON_G12A_MIPI_DPHY_ANALOG PHY_MESON_AXG_PCIE
    PHY_MESON_AXG_MIPI_PCIE_ANALOG PHY_MESON_AXG_MIPI_DPHY
    SND_MESON_AXG_SPDIFIN SND_MESON_AXG_SPDIFOUT SND_MESON_G12A_TOACODEC
    SND_SOC_SPDIF SND_SOC_MESON_T9015 VT KEYBOARD_ATKBD SERIO INPUT_LEDS
    MMC_BLOCK PWRSEQ_EMMC MQ_IOSCHED_DEADLINE MQ_IOSCHED_KYBER IOSCHED_BFQ
    XZ_DEC_X86 XZ_DEC_POWERPC XZ_DEC_ARM XZ_DEC_ARMTHUMB XZ_DEC_SPARC XZ_DEC_RISCV'

# Check the final Kconfig result for each build, including after the variant
# overrides. This mode can also run on the host against an exported .config.
check_profile() {
    cfg=$1
    required='ARCH_MESON ARM64_4K_PAGES DEVTMPFS_MOUNT RD_GZIP RD_XZ XZ_DEC_ARM64
        PSTORE_RAM PSTORE_CONSOLE SERIAL_MESON_CONSOLE UNIX98_PTYS
        USB_CONFIGFS_NCM USB_CONFIGFS_ECM USB_DWC2_PERIPHERAL USB_DWC3_MESON_G12A PHY_MESON_GXL_USB2
        COMMON_CLK_AXG COMMON_CLK_AXG_AUDIO PINCTRL_MESON_AXG RESET_MESON_AUDIO_ARB I2C_MESON
        SND_MESON_AXG_SOUND_CARD SND_SOC_CMCC_S1_CODECS SND_MESON_AXG_TDMIN
        SND_SOC_DMIC SND_MESON_AXG_PDM SND_MESON_AXG_TDMOUT SND_MESON_AXG_TODDR SND_MESON_AXG_FRDDR
        INPUT_EVDEV KEYBOARD_ADC MESON_SARADC LEDS_IS31FL32XX COMMON_CLK_PWM PWM_MESON
        MMC_MESON_GX PWRSEQ_SIMPLE REGULATOR_FIXED_VOLTAGE RTW88_SDIO RTW88_8723DS
        CFG80211_REQUIRE_SIGNED_REGDB BT_HCIUART_SERDEV BT_HCIUART_3WIRE BT_HCIUART_RTL BT_BREDR BT_LE
        ARM_SCPI_PROTOCOL COMMON_CLK_SCPI ARM_SCPI_CPUFREQ CPU_FREQ_DEFAULT_GOV_SCHEDUTIL
        CPU_FREQ_THERMAL THERMAL_DEFAULT_GOV_STEP_WISE SENSORS_ARM_SCPI MESON_GXBB_WATCHDOG
        UNIX INET IPV6 IP_MULTICAST PACKET FILE_LOCKING SYSCTL PROC_PAGE_MONITOR HIGH_RES_TIMERS
        NO_HZ_IDLE ARM_PSCI_CPUIDLE CC_OPTIMIZE_FOR_SIZE SLUB_TINY KALLSYMS STACKPROTECTOR_STRONG SECCOMP
        ARM64_ERRATUM_843419 ARM64_ERRATUM_826319 ARM64_ERRATUM_827319 ARM64_ERRATUM_824069 ARM64_ERRATUM_819472'
    forbidden="$trim COMPAT SWAP DEBUG_FS IKCONFIG FTRACE MAGIC_SYSRQ RD_BZIP2 RD_LZMA RD_LZO RD_LZ4 RD_ZSTD"
    case "$2" in
        speaker-os-radio|speaker-os-trial-radio)
            required="$required MODULES MODULE_SIG MODULE_SIG_FORCE MODULE_SIG_SHA256 BT_HCIUART_H4"
            forbidden="$forbidden MODULE_UNLOAD OF_DYNAMIC" ;;
        *) forbidden="$forbidden MODULES" ;;
    esac
    flash='MTD_NAND_MESON MTD_UBI UBIFS_FS UBIFS_FS_LZO UBIFS_FS_ZLIB UBIFS_FS_ZSTD'
    test_only='SERIAL_AMBA_PL011_CONSOLE VIRTIO_BLK VIRTIO_MMIO MTD_NAND_NANDSIM SND_DUMMY INPUT_UINPUT'
    case "$2" in
        speaker-os|speaker-os-radio) required="$required $flash"; forbidden="$forbidden $test_only"; suffix='' ;;
        speaker-os-trial|speaker-os-trial-radio) forbidden="$forbidden $flash $test_only"; suffix='-trial' ;;
        speaker-os-virt) required="$required $flash $test_only"; suffix='-virt' ;;
        *) echo 'Unknown S1 kernel profile' >&2; exit 2 ;;
    esac
    for pair in NR_CPUS=4 ARM64_VA_BITS=39 PGTABLE_LEVELS=3 "LOCALVERSION=\"-cmcc-s1$suffix\""; do
        grep -Fqx "CONFIG_$pair" "$cfg" || { echo "Missing CONFIG_$pair" >&2; exit 1; }
    done
    for symbol in $required; do
        grep -Fxq "CONFIG_$symbol=y" "$cfg" || { echo "Missing CONFIG_$symbol" >&2; exit 1; }
    done
    for symbol in $forbidden; do
        if grep -Eq "^CONFIG_$symbol=[ym]$" "$cfg"; then
            echo "Unexpected CONFIG_$symbol" >&2; exit 1
        fi
    done
}
if [ "${1:-}" = check ]; then
    check_profile "$2" "$3"
    exit 0
fi

# 835769 is a compiler workaround, not a Linux 7.3 Kconfig symbol.
"${CROSS_COMPILE}gcc" -Q --help=target | grep -Eq 'mfix-cortex-a53-835769[[:space:]]+\[enabled\]' || {
    echo 'S1 needs a compiler with the Cortex-A53 835769 workaround' >&2; exit 1
}
set --
for symbol in $trim; do set -- "$@" -d "$symbol"; done
scripts/config "$@" --set-str LOCALVERSION '-cmcc-s1' -d LOCALVERSION_AUTO \
    --set-val NR_CPUS 4 -d ARM64_VA_BITS_52 -d ARM64_VA_BITS_48 -e ARM64_VA_BITS_39 \
    -d HZ_PERIODIC -e NO_HZ_IDLE -e HIGH_RES_TIMERS -e CPU_IDLE -e ARM_PSCI_CPUIDLE \
    -e CC_OPTIMIZE_FOR_SIZE -e SLUB_TINY -d COMPAT -d SWAP -d HUGETLBFS \
    -d RD_BZIP2 -d RD_LZMA -d RD_LZO -d RD_LZ4 -d RD_ZSTD -e RD_XZ -e RD_GZIP \
    -d INPUT_MOUSE -d INPUT_MOUSEDEV -d INPUT_UINPUT -d HID_SUPPORT -d SND_USB -d SND_DRIVERS \
    -d SND_VERBOSE_PROCFS -d ETHERNET -d USB_NET_DRIVERS -d IPV6_SIT -d NETWORK_FILESYSTEMS \
    -d LEGACY_PTYS -d DEBUG_FS -d IKCONFIG -d KUNIT -d FTRACE -d MAGIC_SYSRQ \
    -d DEBUG_INFO -d DYNAMIC_DEBUG -d RUNTIME_TESTING_MENU -d KALLSYMS_ALL \
    -e FILE_LOCKING -e PRINTK_TIME -e PROC_PAGE_MONITOR -e POSIX_TIMERS -e ADVISE_SYSCALLS \
    -e STACKPROTECTOR -e STACKPROTECTOR_STRONG -e SECCOMP -e ARM64_ERRATUM_843419 \
    -e ARM64_ERRATUM_826319 -e ARM64_ERRATUM_827319 -e ARM64_ERRATUM_824069 -e ARM64_ERRATUM_819472
make olddefconfig

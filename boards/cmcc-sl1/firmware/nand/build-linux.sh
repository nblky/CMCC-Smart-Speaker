#!/bin/sh
# Build the CMCC SL1 Linux 7.3 NAND RAM diagnostic and a compact FIT.
set -eu

if [ "$#" -ne 3 ]; then
    echo "Usage: $0 BASE_CONFIG ROOTFS.cpio OUTPUT_DIR" >&2
    exit 2
fi

project=$(CDPATH='' cd -- "$(dirname "$0")/../.." && pwd)
nand="$project/firmware/nand"
test -r "$1"
test -r "$2"
mkdir -p "$3"
output=$(CDPATH='' cd -- "$3" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
cp "$1" "$scratch/base.config"
cp "$2" "$output/rootfs.cpio.tmp"
mv "$output/rootfs.cpio.tmp" "$output/rootfs.cpio"

image=cmcc-sl1-kbuild:bookworm
sources=cmcc-sl1-kbuild-61230:/work:ro
wifi_probe=${CMCC_WIFI_PROBE:-0}
cpu_freq=${CMCC_CPUFREQ:-0}
case "$wifi_probe" in
    0|1|conn|gen2) ;;
    *) echo 'CMCC_WIFI_PROBE must be 0, 1, conn, or gen2' >&2; exit 2 ;;
esac
if [ "${CMCC_BT_HCI:-0}" = 1 ] && [ "$wifi_probe" != gen2 ]; then
    echo 'CMCC_BT_HCI=1 requires CMCC_WIFI_PROBE=gen2' >&2
    exit 2
fi
if [ "${CMCC_IO_DEFER:-0}" = 1 ] && { [ "$wifi_probe" != gen2 ] || [ "${CMCC_BOARD_IO:-0}" != 1 ] || [ -z "${CMCC_MT8516_AUDIO_SOURCE:-}" ]; }; then
    echo 'Staged peripheral probing requires board I/O, MT8516 audio and the gen2 RAM build' >&2
    exit 2
fi
if [ "$wifi_probe" = conn ] || [ "$wifi_probe" = gen2 ]; then
    overlay="$scratch/radio-root"
    mkdir -p "$overlay/usr/sbin" "$overlay/lib/firmware/sl1"
    install -m 755 "$project/firmware/sl1-radio-nvram" "$overlay/usr/sbin/"
    ln -s /run/sl1-radio-nvram/WIFI "$overlay/lib/firmware/sl1/WIFI"
    (
        cd "$overlay"
        set -- usr/sbin/sl1-radio-nvram lib/firmware/sl1 lib/firmware/sl1/WIFI
        if [ "${CMCC_BT_HCI:-0}" = 1 ]; then
            ln -s /run/sl1-radio-nvram/BT_Addr lib/firmware/sl1/BT_Addr
            set -- "$@" lib/firmware/sl1/BT_Addr
        fi
        if [ "$wifi_probe" = gen2 ]; then
            mkdir -p etc/init.d
            install -m 755 "$project/firmware/usb-network" usr/sbin/usb-network
            install -m 755 "$project/firmware/usb-login" usr/sbin/usb-login
            set -- "$@" usr/sbin/usb-network usr/sbin/usb-login
            install -m 755 "$project/firmware/rcS" etc/init.d/rcS
            set -- "$@" etc/init.d/rcS
        fi
        printf '%s\n' "$@" | cpio -o -H newc
    ) >> "$output/rootfs.cpio"
fi
if [ "$cpu_freq" = 1 ] && [ "$wifi_probe" != gen2 ]; then
    overlay="$scratch/cpufreq-init"
    mkdir -p "$overlay/etc/init.d"
    install -m 755 "$project/firmware/rcS" "$overlay/etc/init.d/rcS"
    (cd "$overlay" && printf '%s\n' etc/init.d/rcS | cpio -o -H newc) >> "$output/rootfs.cpio"
fi

ep0_sources=
thermal_source=
cpu_freq_source=
socinfo_source=
if [ "$cpu_freq" = 1 ]; then
    cpu_freq_source=drivers/cpufreq/mediatek-cpufreq.c
    socinfo_source=drivers/soc/mediatek/mtk-socinfo.c
fi
if [ "${CMCC_CPU_THERMAL:-0}" = 1 ] || [ -n "$cpu_freq_source" ]; then
    thermal_source=drivers/thermal/mediatek/auxadc_thermal.c
fi
if [ "${CMCC_EP0_TRACE:-0}" = 1 ]; then
    ep0_sources='drivers/usb/musb/mediatek.c drivers/usb/musb/musb_core.c drivers/usb/musb/musb_core.h drivers/usb/musb/musb_gadget_ep0.c'
fi
docker run --rm --network none -v "$sources" -v "$scratch:/scratch" \
    -e CMCC_WIFI_PROBE="$wifi_probe" "$image" sh -ec '
    cd /work/linux-7.3
    for path in "$@"; do
        mkdir -p "/scratch/$(dirname "$path")"
        cp "$path" "/scratch/$path"
    done
    if [ "$CMCC_WIFI_PROBE" != 0 ]; then
        cp -a drivers/soc/mediatek /scratch/mediatek
    fi
    if [ "$CMCC_WIFI_PROBE" = conn ] || [ "$CMCC_WIFI_PROBE" = gen2 ]; then
        mkdir -p /scratch/drivers/pmdomain/mediatek
        cp drivers/pmdomain/mediatek/mtk-pm-domains.c /scratch/drivers/pmdomain/mediatek/
    fi
' sh drivers/mtd/nand/raw/mtk_nand.c drivers/mtd/nand/ecc-mtk.c $ep0_sources $thermal_source $cpu_freq_source $socinfo_source
patch -s -d "$scratch" -p1 < "$nand/linux-7.3-mt8167.patch"
set --
if [ "$wifi_probe" != 0 ]; then
    printf '\nobj-y += sl1-wifi-probe.o\n' >> "$scratch/mediatek/Makefile"
    if [ "$wifi_probe" = conn ] || [ "$wifi_probe" = gen2 ]; then
        printf 'CFLAGS_sl1-wifi-probe.o += -DSL1_ENABLE_SPM_REGWR\n' >> "$scratch/mediatek/Makefile"
        if [ "${CMCC_BT_HCI:-0}" = 1 ]; then
            printf 'obj-m += sl1_radio.o\nsl1_radio-y := sl1-btif-probe.o sl1-wlan-boot.o sl1-bt-hci.o\n' >> "$scratch/mediatek/Makefile"
        else
            printf 'obj-y += sl1-btif-probe.o sl1-wlan-boot.o\n' >> "$scratch/mediatek/Makefile"
        fi
        cp "$nand/sl1-btif.h" "$nand/sl1-btif-probe.c" "$nand/sl1-wlan-boot.c" "$nand/sl1-wlan-boot.h" "$scratch/mediatek/"
    fi
    if [ "$wifi_probe" = gen2 ]; then
        if [ "${CMCC_BT_HCI:-0}" = 1 ]; then
            cp "$nand/sl1-bt-hci.c" "$scratch/mediatek/"
            printf 'CFLAGS_sl1-btif-probe.o += -DSL1_ENABLE_HCI\n' >> "$scratch/mediatek/Makefile"
        fi
        : "${CMCC_GEN2_SOURCE:?set to the unmodified MT8516 BSP gen2 source directory}"
        gen2="$scratch/mediatek/gen2"
        mkdir "$gen2"
        cp -R "$CMCC_GEN2_SOURCE"/. "$gen2/"
        patch -s -d "$gen2" -p1 < "$nand/gen2-linux-7.3.patch"
        patch -s -d "$gen2" -p1 < "$nand/gen2-softap.patch"
        patch -s -d "$gen2" -p1 < "$nand/gen2-setup-scan.patch"
        cp "$nand/sl1-wlan-boot.h" "$gen2/"
        printf 'obj-y += gen2/\n' >> "$scratch/mediatek/Makefile"
    fi
    cp "$nand/sl1-wifi-probe.c" "$scratch/mediatek/"
    set -- -v "$scratch/mediatek:/work/linux-7.3/drivers/soc/mediatek:ro"
fi
if [ "$wifi_probe" = conn ] || [ "$wifi_probe" = gen2 ]; then
    patch -s -d "$scratch" -p1 < "$nand/linux-7.3-conn-trace.patch"
    domain_driver=drivers/pmdomain/mediatek/mtk-pm-domains.c
    set -- "$@" -v "$scratch/$domain_driver:/work/linux-7.3/$domain_driver:ro"
fi
if [ -n "$ep0_sources" ]; then
    patch -s -d "$scratch" -p1 < "$nand/linux-7.3-musb-ep0-trace.patch"
    for path in $ep0_sources; do
        set -- "$@" -v "$scratch/$path:/work/linux-7.3/$path:ro"
    done
fi
if [ -n "$thermal_source" ]; then
    patch -s -d "$scratch" -p1 < "$nand/linux-7.3-mt8516-thermal.patch"
    set -- "$@" -v "$scratch/$thermal_source:/work/linux-7.3/$thermal_source:ro"
fi

if [ -n "$cpu_freq_source" ]; then
    patch -s -d "$scratch" -p1 < "$nand/linux-7.3-mt8516-cpufreq.patch"
    patch -s -d "$scratch" -p1 < "$nand/linux-7.3-mt8516-socinfo.patch"
    set -- "$@" -v "$scratch/$cpu_freq_source:/work/linux-7.3/$cpu_freq_source:ro"
    if [ "$wifi_probe" = 0 ]; then
        set -- "$@" -v "$scratch/$socinfo_source:/work/linux-7.3/$socinfo_source:ro"
    else
        cp "$scratch/$socinfo_source" "$scratch/mediatek/mtk-socinfo.c"
    fi
fi

# The kernel source already has the CMCC SL1 DTB target. Put the board base
# before this variant so quoted includes still resolve against the kernel tree.
{
    cat "$project/mainline/mt8516-cmcc-sl1.dts"
    sed '/^#include "mt8516-cmcc-sl1.dts"$/d' "$nand/mt8516-cmcc-sl1-nand.dts"
} > "$scratch/cmcc-sl1.dts"
if [ -n "$thermal_source" ]; then
    cat "$nand/sl1-cpu-thermal.dtsi" >> "$scratch/cmcc-sl1.dts"
fi
if [ -n "$cpu_freq_source" ]; then
    cat "$nand/sl1-cpu-freq.dtsi" "$nand/sl1-socinfo.dtsi" >> "$scratch/cmcc-sl1.dts"
fi
if [ "${CMCC_BOARD_IO:-0}" = 1 ]; then
    cat "$nand/sl1-board-io.dtsi" >> "$scratch/cmcc-sl1.dts"
fi
if [ "${CMCC_IO_DEFER:-0}" = 1 ]; then
    cat "$nand/sl1-mic-i2c-probe.dtsi" >> "$scratch/cmcc-sl1.dts"
fi
if [ -n "${CMCC_MT8516_AUDIO_SOURCE:-}" ]; then
    # lidar-linux/sound/soc/mediatek from lidar-mainline b4632ac.
    audio="$CMCC_MT8516_AUDIO_SOURCE"
    test -r "$audio/mt8516/mt8516-afe-pcm.c"
    audio_rel=sound/soc/mediatek
    clock_rel=drivers/clk/mediatek/clk-mt8516.c
    docker run --rm --network none -v "$sources" -v "$scratch:/scratch" "$image" sh -ec '
        cd /work/linux-7.3
        mkdir -p "/scratch/$1" "/scratch/$(dirname "$2")"
        cp -a "$1"/. "/scratch/$1/"
        cp "$2" "/scratch/$2"
    ' sh "$audio_rel" "$clock_rel"
    patch -s -d "$scratch" -p1 < "$nand/linux-7.3-mt8516-auddiv.patch"
    afe="$scratch/$audio_rel/mt8516"
    mkdir -p "$afe"
    cp "$audio/mt8516"/mt8516-afe-*.[ch] "$audio/mt8516/mt8516-reg.h" "$afe/"
    sed '/# machine driver/,$d' "$audio/mt8516/Makefile" > "$afe/Makefile"
    if [ "${CMCC_BOARD_IO:-0}" = 1 ]; then
        patch -s -d "$afe" -p1 < "$nand/lidar-mt8516-adda.patch"
        cp "$nand/mt8516-adda.c" "$afe/"
        printf 'snd-soc-mt8516-afe-y += mt8516-adda.o\n' >> "$afe/Makefile"
        cp "$nand/sl1-es7210.c" "$nand/sl1-sound.c" "$afe/"
        printf 'obj-$(CONFIG_SND_SOC_MT8516) += sl1-es7210.o sl1-sound.o\n' >> "$afe/Makefile"
        adc_bus=i2c0
        if [ "${CMCC_IO_DEFER:-0}" = 1 ]; then adc_bus=sl1_mic_gpio_bus; fi
    fi
    sed -n '/^config SND_SOC_MT8516$/,/^config SND_SOC_MT8516_AMAZON_LIDAR$/{ /^config SND_SOC_MT8516_AMAZON_LIDAR$/!p; }' "$audio/Kconfig" >> "$scratch/$audio_rel/Kconfig"
    printf 'obj-$(CONFIG_SND_SOC_MT8516) += mt8516/\n' >> "$scratch/$audio_rel/Makefile"
    cat "$nand/sl1-pwm-leds.dtsi" "$nand/sl1-mt8516-afe.dtsi" >> "$scratch/cmcc-sl1.dts"
    if [ "${CMCC_BOARD_IO:-0}" = 1 ]; then
        sed "s/&SL1_ADC_BUS/\&$adc_bus/" "$nand/sl1-mic-array.dtsi" >> "$scratch/cmcc-sl1.dts"
        echo '&afe { mediatek,apmixedsys = <&apmixedsys>; };' >> "$scratch/cmcc-sl1.dts"
    fi
    set -- "$@" -v "$scratch/$audio_rel:/work/linux-7.3/$audio_rel:ro" -v "$scratch/$clock_rel:/work/linux-7.3/$clock_rel:ro"
fi
bootlog_args=
if [ "${CMCC_BOOT_LOG:-0}" = 1 ]; then
    if [ "$wifi_probe" != 0 ]; then
        echo 'The Wi-Fi RAM probe cannot be combined with NAND boot logging' >&2
        exit 2
    fi
    cat "$nand/usrdata-bootlog.dtsi" >> "$scratch/cmcc-sl1.dts"
    bootlog_args=' ubi.mtd=USRDATA,2048 cmcc.bootlog=1'
fi
if [ "$wifi_probe" = conn ] || [ "$wifi_probe" = gen2 ]; then
    cat "$nand/sl1-conn-domain.dtsi" >> "$scratch/cmcc-sl1.dts"
fi
if [ "$wifi_probe" = gen2 ]; then
    cat >> "$scratch/cmcc-sl1.dts" <<'EOF'
&sl1_wlan {
    compatible = "cmcc,sl1-wlan";
    cmcc,btif = <&sl1_btif>;
    power-domains = <&sl1_conn_pd MT8167_POWER_DOMAIN_CONN>;
};
EOF
fi

docker run --rm --network none -v "$sources" -v "$output:/out" "$@" \
    -v "$scratch/base.config:/base.config:ro" \
    -v "$scratch/drivers/mtd/nand/raw/mtk_nand.c:/work/linux-7.3/drivers/mtd/nand/raw/mtk_nand.c:ro" \
    -v "$scratch/drivers/mtd/nand/ecc-mtk.c:/work/linux-7.3/drivers/mtd/nand/ecc-mtk.c:ro" \
    -v "$scratch/cmcc-sl1.dts:/work/linux-7.3/arch/arm64/boot/dts/mediatek/mt8516-cmcc-sl1.dts:ro" \
    -e CMCC_WIFI_PROBE="$wifi_probe" -e CMCC_BOARD_IO="${CMCC_BOARD_IO:-0}" \
    -e CMCC_CPU_THERMAL="${CMCC_CPU_THERMAL:-0}" -e CMCC_CPUFREQ="$cpu_freq" \
    -e CMCC_MODULE_TEST="${CMCC_MODULE_TEST:-0}" \
    -e CMCC_AUDIO="${CMCC_MT8516_AUDIO_SOURCE:+1}" \
    -e CMCC_IO_DEFER="${CMCC_IO_DEFER:-0}" \
    -e CMCC_BT_HCI="${CMCC_BT_HCI:-0}" -e ARCH=arm64 -e KBUILD_BUILD_USER=cmcc -e KBUILD_BUILD_HOST=sl1 "$image" sh -ec '
        cd /work/linux-7.3
        mkdir /build
        cp /base.config /build/.config
        scripts/config --file /build/.config --set-str INITRAMFS_SOURCE /out/rootfs.cpio \
            -e MTD -e MTD_RAW_NAND -e MTD_NAND_ECC_MEDIATEK -e MTD_NAND_MTK \
            -e MTD_UBI -e MISC_FILESYSTEMS -e UBIFS_FS -e UBIFS_FS_LZO
        if [ "$CMCC_WIFI_PROBE" != 0 ]; then
            scripts/config --file /build/.config -e NET -e PACKET -e INET \
                -e NETDEVICES -e WLAN -e WIRELESS -e CFG80211 -e RFKILL -e PROC_FS \
                --set-str LOCALVERSION "-cmcc-sl1-wifi-probe"
        fi
        if [ "$CMCC_WIFI_PROBE" = conn ] || [ "$CMCC_WIFI_PROBE" = gen2 ]; then
            scripts/config --file /build/.config -e PM -e MTK_SCPSYS_PM_DOMAINS -e DEBUG_FS \
                --set-str LOCALVERSION "-cmcc-sl1-conn-probe-trace"
        fi
        if [ "$CMCC_WIFI_PROBE" = gen2 ]; then
            scripts/config --file /build/.config -e MODULES -e UNIX -e EVENTFD -e USB_CONFIGFS_NCM --set-str LOCALVERSION "-cmcc-sl1-gen2"
            set -- MTK_PLATFORM=mt8167 CONFIG_ARCH_MT8167=y CONFIG_MTK_COMBO_WIFI=m
        fi
        if [ "$CMCC_BT_HCI" = 1 ]; then
            scripts/config --file /build/.config -e HIGH_RES_TIMERS -e TIMERFD -e SIGNALFD -e EPOLL -e SYSVIPC -e CRYPTO_USER_API_SKCIPHER -e CRYPTO_ECB -e BT -e BT_BREDR -e BT_LE -e BT_HCIUART -e BT_HCIUART_H4
        fi
        if [ "$CMCC_BOARD_IO" = 1 ]; then
            scripts/config --file /build/.config -e INPUT -e INPUT_EVDEV -e INPUT_KEYBOARD -e KEYBOARD_GPIO -e KEYBOARD_MATRIX \
                -e I2C -e I2C_CHARDEV -e I2C_MT65XX -e GPIO_CDEV
        fi
        if [ "$CMCC_AUDIO" = 1 ] && [ "$CMCC_BOARD_IO" = 1 ]; then
            scripts/config --file /build/.config -e REGULATOR -e REGULATOR_FIXED_VOLTAGE
        fi
        if [ "$CMCC_AUDIO" = 1 ]; then
            scripts/config --file /build/.config -e SOUND -e SND -e SND_SOC -e SND_SOC_MT8516 -e REGMAP_I2C \
                -e PWM -e PWM_MEDIATEK -e NEW_LEDS -e LEDS_CLASS -e LEDS_PWM
        fi
        if [ "$CMCC_IO_DEFER" = 1 ]; then
            scripts/config --file /build/.config -m KEYBOARD_GPIO -m I2C_MT65XX -m I2C_GPIO -m I2C_ALGOBIT \
                -m SND_SOC_MT8516 -m PWM_MEDIATEK -m LEDS_PWM
        fi
        if [ "$CMCC_CPUFREQ" = 1 ]; then
            scripts/config --file /build/.config -e MODULES -e REGULATOR \
                -e THERMAL -e THERMAL_OF -e MTK_THERMAL -e NVMEM \
                -m MTK_SOC_THERMAL -m NVMEM_MTK_EFUSE \
                -e CPU_FREQ -e CPU_FREQ_DEFAULT_GOV_SCHEDUTIL -e CPU_FREQ_GOV_SCHEDUTIL \
                -e CPU_THERMAL -e MFD_SYSCON -m ARM_MEDIATEK_CPUFREQ -m MTK_SOCINFO
        elif [ "$CMCC_CPU_THERMAL" = 1 ]; then
            scripts/config --file /build/.config -e THERMAL -e THERMAL_OF \
                -e MTK_THERMAL -e MTK_SOC_THERMAL -e NVMEM -e NVMEM_MTK_EFUSE
        fi
        if [ "$CMCC_MODULE_TEST" = 1 ]; then
            scripts/config --file /build/.config -e MODULES -e MODULE_UNLOAD -d MODULE_FORCE_UNLOAD \
                --set-str LOCALVERSION "-cmcc-sl1-modtest"
        fi
        make O=/build olddefconfig
        required="MTD MTD_RAW_NAND MTD_NAND_ECC_MEDIATEK MTD_NAND_MTK MTD_UBI UBIFS_FS UBIFS_FS_LZO"
        if [ "$CMCC_CPUFREQ" = 1 ]; then
            required="$required THERMAL THERMAL_OF CPU_THERMAL CPU_FREQ_DEFAULT_GOV_SCHEDUTIL"
            for module in MTK_SOC_THERMAL NVMEM_MTK_EFUSE ARM_MEDIATEK_CPUFREQ MTK_SOCINFO; do
                grep -Fx "CONFIG_$module=m" /build/.config
            done
        elif [ "$CMCC_CPU_THERMAL" = 1 ]; then
            required="$required THERMAL THERMAL_OF MTK_SOC_THERMAL NVMEM_MTK_EFUSE"
        fi
        if [ "$CMCC_WIFI_PROBE" = gen2 ]; then required="$required USB_CONFIGFS_NCM EVENTFD"; fi
        if [ "$CMCC_AUDIO" = 1 ]; then
            required="$required SND_SOC_MT8516 SND_SOC_MEDIATEK PWM_MEDIATEK LEDS_PWM"
        fi
        if [ "$CMCC_BOARD_IO" = 1 ]; then
            required="$required INPUT INPUT_EVDEV KEYBOARD_GPIO KEYBOARD_MATRIX I2C I2C_CHARDEV I2C_MT65XX GPIO_CDEV"
        fi
        if [ "$CMCC_WIFI_PROBE" != 0 ]; then
            required="$required NET PACKET INET WLAN CFG80211 RFKILL PROC_FS"
        fi
        if [ "$CMCC_WIFI_PROBE" = conn ] || [ "$CMCC_WIFI_PROBE" = gen2 ]; then
            required="$required PM PM_GENERIC_DOMAINS MTK_SCPSYS_PM_DOMAINS"
        fi
        if [ "$CMCC_BT_HCI" = 1 ]; then
            required="$required HIGH_RES_TIMERS TIMERFD SIGNALFD EPOLL SYSVIPC CRYPTO_USER_API_SKCIPHER BT BT_BREDR BT_LE BT_HCIUART BT_HCIUART_H4"
        fi
        if [ "$CMCC_MODULE_TEST" = 1 ]; then
            required="$required MODULES MODULE_UNLOAD"
            grep -Fx "# CONFIG_MODULE_FORCE_UNLOAD is not set" /build/.config
        fi
        for opt in $required; do
            value=y
            case "$CMCC_IO_DEFER:$opt" in
                1:KEYBOARD_GPIO|1:I2C_MT65XX|1:SND_SOC_MT8516|1:SND_SOC_MEDIATEK|1:PWM_MEDIATEK|1:LEDS_PWM) value=m ;;
            esac
            grep -Fx "CONFIG_$opt=$value" /build/.config
        done
        make O=/build -j"$(nproc)" "$@" Image mediatek/mt8516-cmcc-sl1.dtb
        if [ "$CMCC_WIFI_PROBE" = gen2 ] || [ "$CMCC_CPUFREQ" = 1 ]; then
            make O=/build -j"$(nproc)" "$@" modules
        fi
        if [ "$CMCC_CPUFREQ" = 1 ]; then
            mkdir -p /build/cpufreq-root/lib/modules
            install -m 644 /build/drivers/nvmem/nvmem_mtk-efuse.ko \
                /build/drivers/thermal/mediatek/auxadc_thermal.ko \
                /build/drivers/cpufreq/mediatek-cpufreq.ko \
                /build/drivers/soc/mediatek/mtk-socinfo.ko /build/cpufreq-root/lib/modules/
            (
                cd /build/cpufreq-root
                printf "%s\\n" lib/modules lib/modules/*.ko | cpio -o -H newc
            ) >> /out/rootfs.cpio
        fi
        if [ "$CMCC_WIFI_PROBE" = gen2 ]; then
            module=/build/drivers/soc/mediatek/gen2/wlan_gen2.ko
            mkdir -p /build/gen2-root/lib/modules
            install -m 644 "$module" /build/gen2-root/lib/modules/wlan_gen2.ko
            cp "$module" /out/wlan_gen2.ko
            (
                cd /build/gen2-root
                set -- lib/modules lib/modules/wlan_gen2.ko
                if grep -Fqx CONFIG_BLK_DEV_LOOP=m /build/.config; then
                    install -m 644 /build/drivers/block/loop.ko lib/modules/
                    cp lib/modules/loop.ko /out/loop.ko
                    set -- "$@" lib/modules/loop.ko
                fi
                if [ "$CMCC_BT_HCI" = 1 ]; then
                    install -m 644 /build/drivers/soc/mediatek/sl1_radio.ko lib/modules/
                    set -- "$@" lib/modules/sl1_radio.ko
                fi
                if [ "$CMCC_IO_DEFER" = 1 ]; then
                    for mod in drivers/input/keyboard/gpio_keys drivers/i2c/busses/i2c-mt65xx \
                        drivers/i2c/algos/i2c-algo-bit drivers/i2c/busses/i2c-gpio \
                        drivers/pwm/pwm-mediatek drivers/leds/leds-pwm \
                        sound/soc/mediatek/common/snd-soc-mtk-common sound/soc/mediatek/mt8516/snd-soc-mt8516-afe \
                        sound/soc/mediatek/mt8516/sl1-es7210 sound/soc/mediatek/mt8516/sl1-sound; do
                        install -m 644 "/build/$mod.ko" lib/modules/
                        set -- "$@" "lib/modules/${mod##*/}.ko"
                    done
                fi
                printf "%s\n" "$@" | cpio -o -H newc
            ) >> /out/rootfs.cpio
        fi
        if [ "$CMCC_WIFI_PROBE" = gen2 ] || [ "$CMCC_CPUFREQ" = 1 ]; then
            make O=/build -j"$(nproc)" "$@" Image
        fi
        cp /build/arch/arm64/boot/Image /build/.config /out/
        cp /build/arch/arm64/boot/dts/mediatek/mt8516-cmcc-sl1.dtb /out/cmcc-sl1.dtb
    '

cd "$output"
if [ "$wifi_probe" = conn ] || [ "$wifi_probe" = gen2 ]; then
    bootlog_args=' pd_ignore_unused'
fi
if [ -n "$bootlog_args" ]; then
    bootargs=$(fdtget -t s cmcc-sl1.dtb /chosen bootargs)
    fdtput -t s cmcc-sl1.dtb /chosen bootargs "$bootargs$bootlog_args"
fi
if [ "${CMCC_MODULE_TEST:-0}" = 1 ]; then
    gzip -n -6 -c Image > Image.gz
else
    gzip -n -1 -c Image > Image.gz
fi
cp "$nand/bootimg2.its" linux-nand-ram.its
mkimage -f linux-nand-ram.its linux-nand-ram.itb
test "$(wc -c < linux-nand-ram.itb)" -le 6029312
if [ "${CMCC_ROOTFS2_SERVICES:-0}" = 1 ]; then
    cp cmcc-sl1.dtb cmcc-sl1-services.dtb
    uboot=/soc/nand-controller@11001000/nand@0/partitions/partition@c0000
    fdtput -c cmcc-sl1-services.dtb "$uboot"
    fdtput -t s cmcc-sl1-services.dtb "$uboot" label UBOOT
    fdtput -t x cmcc-sl1-services.dtb "$uboot" reg c0000 80000
    fdtput cmcc-sl1-services.dtb "$uboot" read-only
    bootargs=$(fdtget -t s cmcc-sl1.dtb /chosen bootargs)
    if [ "$cpu_freq" = 1 ] && [ "${CMCC_CPUFREQ_AUTOSTART:-0}" != 1 ]; then
        bootargs="$bootargs cmcc.cpufreq=manual"
    fi
    fdtput -t s cmcc-sl1-services.dtb /chosen bootargs \
        "$bootargs ubi.mtd=ROOTFS2,2048 cmcc.wake_from_rootfs2=1"
    sed 's/"cmcc-sl1.dtb"/"cmcc-sl1-services.dtb"/' linux-nand-ram.its > bootimg2.its
    mkimage -f bootimg2.its BOOTIMG2.itb
    test "$(wc -c < BOOTIMG2.itb)" -le 6029312
    exit 0
fi
[ "$wifi_probe" = 0 ] || exit 0

cp cmcc-sl1.dtb cmcc-sl1-slot2.dtb
fdtput -t s cmcc-sl1-slot2.dtb /chosen bootargs \
    "console=ttynull clk_ignore_unused ubi.mtd=ROOTFS2,2048 root=ubi0:aud8516p1v2-consys-slc-128-rootfs rootfstype=ubifs ro rdinit=/init-from-nand$bootlog_args"
sed -e 's/"cmcc-sl1.dtb"/"cmcc-sl1-slot2.dtb"/' \
    -e 's/Linux RAM image for U-Boot/Linux BOOTIMG2 for ROOTFS2/' \
    -e 's/ with BusyBox RAM root/ with a NAND root volume/' linux-nand-ram.its > bootimg2.its
mkimage -f bootimg2.its BOOTIMG2.itb
test "$(wc -c < BOOTIMG2.itb)" -le 6029312

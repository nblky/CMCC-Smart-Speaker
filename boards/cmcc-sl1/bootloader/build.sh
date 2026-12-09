#!/bin/sh
# Rebuild the four-core NAND cold-boot profile from the archived board release.
set -eu
mkdir -p /work/src
tar -xf /source.tar.gz -C /work/src --strip-components=1
export CMCC_UBOOT_STANDALONE=1 CMCC_UBOOT_PSCI=1 CMCC_UBOOT_LINUX_EL1=1
export CMCC_UBOOT_NAND=1 CMCC_UBOOT_AUTOBOOT_SLOT2=1 CMCC_UBOOT_LTO=1
export CMCC_UBOOT_WLAN_IRQ=1 CMCC_UBOOT_AUDIO_IRQ=1 CMCC_UBOOT_SHA256_CE=1
sh /project/firmware/uboot-stage/build.sh
export CMCC_SPL_DDR1600=1 CMCC_SPL_ARM64_BRANCH_FILTER=1 CMCC_SPL_REHEARSAL=0
sh /project/firmware/spl/cold-boot/build.sh
cd /out
sha256sum UBOOT-cold.gfh u-boot-cmcc-sl1.bin > SHA256SUMS

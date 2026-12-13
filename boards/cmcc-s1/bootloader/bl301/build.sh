#!/bin/sh
# Run in cmcc-speaker-buildroot:local with this directory mounted read-only.
set -eu
src=$(dirname "$0")
out=${1:?output directory required}
cross=${CROSS_COMPILE:-arm-linux-gnueabihf-}
mkdir -p "$out"
"${cross}gcc" -mcpu=cortex-m3 -mthumb -mfloat-abi=soft -Os -ffreestanding \
    -fno-pic -fno-pie -fno-stack-protector -Wall -Wextra -Werror \
    -c "$src/dvfs.c" -o "$out/dvfs.o"
"${cross}ld" -Ttext=0x1000b800 --defsym=dvfs_reply=0x1000b840 \
    -e get_dvfs_info "$out/dvfs.o" -o "$out/dvfs.elf"
"${cross}objcopy" -O binary -j .text "$out/dvfs.elf" "$out/dvfs.bin"
"${cross}objdump" -d "$out/dvfs.elf"
sha256sum "$out/dvfs.bin"

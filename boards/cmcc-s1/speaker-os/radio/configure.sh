#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
radio=$(dirname "$0")
patch -F0 -p1 < "$radio/sdio.patch"
cp "$radio"/combo.[ch] drivers/mmc/core/
printf '\nobj-y += combo.o\n' >> drivers/mmc/core/Makefile
cat "$radio/combo.dtsi" >> arch/arm64/boot/dts/amlogic/meson-axg-cmcc-s1.dts
scripts/config -e MODULES -d MODULE_UNLOAD -e MODULE_SIG -e MODULE_SIG_FORCE \
    -e MODULE_SIG_SHA256 -d MODULE_SIG_ALL -e BT_HCIUART_H4
make olddefconfig

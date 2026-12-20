#!/bin/sh
set -eu

target=$1
board=$BR2_EXTERNAL_CMCC_SPEAKER_PATH/boards/cmcc-s1
kernel=${CMCC_KERNEL_DIR:-$BR2_EXTERNAL_CMCC_SPEAKER_PATH/out/cmcc-s1/kernel}

mkdir -p "$target/lib/modules" "$target/lib/firmware/aic8800_fw"
krel=$(cat "$kernel/kernel.release")
mkdir -p "$target/lib/modules/$krel"
: > "$target/lib/modules/$krel/modules.dep"
: > "$target/lib/modules/$krel/modules.alias"
chmod 0644 "$target/lib/modules/$krel/modules.dep" "$target/lib/modules/$krel/modules.alias"

for mod in aic8800_bsp.ko aic8800_fdrv.ko aic8800_btlpm.ko; do
	test -s "$kernel/modules/$mod"
	install -m 0644 "$kernel/modules/$mod" "$target/lib/modules/$mod"
done

rm -rf "$target/lib/firmware/aic8800_fw/SDIO"
mkdir -p "$target/lib/firmware/aic8800_fw/SDIO"
for fwdir in aic8800D80 aic8800D80N aic8800DC; do
	test -d "$kernel/firmware/aic8800_fw/SDIO/$fwdir"
	cp -a "$kernel/firmware/aic8800_fw/SDIO/$fwdir" "$target/lib/firmware/aic8800_fw/SDIO/"
done

# Drop unused Fortran runtime libraries to keep boot-ram.img within the 48 MiB window.
rm -f "$target/lib"/libgfortran.so* "$target/usr/lib"/libgfortran.so*

# Drop unused English local-TTS data (CMCC-S1 uses HA/cloud assistants) to keep boot-ram.img within 48 MiB.
rm -rf "$target/usr/share/thirdreality/tts"

# Drop RTL8723DS firmware/license staged by the shared S1/MINI-S1 overlay.
rm -rf "$target/lib/firmware/rtw88" "$target/usr/share/licenses/rtw8723d"

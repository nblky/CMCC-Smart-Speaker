#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
root=${1:?target}
test "$root" = /build/cmcc-s1/target
. "$root/etc/default/cmcc-web"
test "$CMCC_MODEL" = CMCC-S1
# Reused Buildroot volumes must never mix a kernel with stale radio modules.
rm -f "$root"/lib/modules/aic8800_*.ko "$root/etc/init.d/S38cmcc-s1-radio"
rm -rf "$root/lib/firmware/aic8800_fw" "$root/usr/share/licenses/aic8800"
if [ -d /staged/radio ]; then
    (cd /staged/radio && sha256sum -c radio.sha256)
    test -x "$root/usr/bin/hciattach"
    test -L "$root/sbin/insmod" || test -x "$root/sbin/insmod"
    for name in aic8800_bsp aic8800_fdrv aic8800_btlpm; do
        install -Dm644 "/staged/radio/modules/$name.ko" "$root/lib/modules/$name.ko"
    done
    mkdir -p "$root/lib/firmware/aic8800_fw"
    cp -r /staged/radio/firmware "$root/lib/firmware/aic8800_fw/SDIO"
    cp -r /staged/radio/licenses "$root/usr/share/licenses/aic8800"
    install -m755 "$(dirname "$0")/S38cmcc-s1-radio" "$root/etc/init.d/"
fi
install -Dm644 "$BUILD_DIR"/fdk-aac-*/NOTICE "$root/usr/share/licenses/fdk-aac/NOTICE"
# An incremental Buildroot target can still contain the old receiver libraries.
rm -f "$root"/usr/lib/libfreeaptx.so* "$root"/usr/lib/libopenaptx.so*
rm -rf "$root/usr/share/licenses/libfreeaptx" "$root/usr/share/licenses/libopenaptx"
# PulseAudio system mode creates this directory even when the server uses
# --disable-shm. Keep transient state off NAND and allow read-only root boots.
mkdir -p "$root/var/lib/pulse"
if ! grep -q '^[^#][^[:space:]]*[[:space:]]\+/var/lib/pulse[[:space:]]' "$root/etc/fstab"; then
    printf '%s\n' 'tmpfs /var/lib/pulse tmpfs mode=0700,size=1m,nodev,nosuid,noexec 0 0' >>"$root/etc/fstab"
fi
# Buildroot does not uninstall packages when reusing a volume. Never ship
# the ARM32 engine or unused local speech data in the ARM64-only image.
rm -rf "$root/usr/share/cmcc-kws" "$root/opt/cmcc-factory-wake" "$root/usr/share/thirdreality/tts"
rm -f "$root/usr/lib/libtensorflowlite_c.so"
# The S1 satellite consumes only protobuf-lite. The full descriptor library
# and the older on-device STT/TTS runtime can survive an incremental build.
grep -aqF libprotobuf-lite.so. "$root/usr/bin/linux-voice-assistant-cpp"
rm -f "$root"/usr/lib/libprotobuf.so* "$root"/usr/lib/liblva_speech.so*
# Keep playback and database libraries, not the desktop CLI tools or the font
# subsetting toolchain. The S1 build does not use Fortran or OpenMP. The
# post-build check resolves dependencies for every remaining executable/plugin.
rm -f "$root/usr/bin/mpv" "$root/usr/bin/sqlite3" "$root/usr/bin/hb-info" \
    "$root/usr/bin/hb-shape" "$root/usr/bin/hb-subset" "$root"/usr/lib/libharfbuzz-subset.so*
for dir in "$root/lib" "$root/usr/lib"; do
    rm -f "$dir"/libgfortran.so* "$dir"/libgomp.so* "$dir"/libstdc++.so.*-gdb.py
done
# The external SDK installs byte-identical copies under /lib and /usr/lib.
# Preserve both paths, including the relative SONAME links used in chroots.
for file in "$root"/usr/lib/libstdc++.so.* "$root"/usr/lib/libatomic.so.* "$root"/usr/lib/libgcc_s.so.*; do
    [ -f "$file" ] && [ ! -L "$file" ] || continue
    base=${file##*/}
    if cmp -s "$file" "$root/lib/$base"; then
        ln -sf "../../lib/$base" "$file"
    fi
done
install -m755 /staged/cmcc-sserverd "$root/usr/bin/cmcc-sserverd"
rm -f "$root/etc/init.d/S50cmcc-sserverd"
printf '%s\n' 'cmcc-sserverd' > "$root/etc/cmcc-s1-rust-mixer"
install -m755 "$(dirname "$0")/S48cmcc-sserverd" "$root/etc/init.d/"
install -m755 "$(dirname "$0")/S51cmcc-services" "$root/etc/init.d/"
# Never inherit a development key from the incremental build volume.
rm -f "$root/etc/cmcc-s1-service.pub"
if [ -f /staged/service.pub ]; then
    test "$(wc -c </staged/service.pub)" -eq 32
    install -m444 /staged/service.pub "$root/etc/cmcc-s1-service.pub"
fi
install -m755 /staged/kws/usr/bin/cmcc-kws "$root/usr/bin/"
for lib in libonnxruntime.so libsherpa-onnx-c-api.so; do
    install -m755 "/staged/kws/usr/lib/$lib" "$root/usr/lib/"
done
for name in encoder.int8.ort decoder.ort joiner.int8.ort tokens.txt keywords.txt base.txt cpu.conf; do
    install -Dm644 "/staged/kws/usr/share/cmcc-kws/$name" "$root/usr/share/cmcc-kws/$name"
done
mkdir -p "$root/usr/share/licenses/cmcc-kws"
install -m644 /staged/kws/usr/share/licenses/cmcc-kws/* "$root/usr/share/licenses/cmcc-kws/"
# The dashboard is embedded in cmcc-web. Clear stale files in reused
# Buildroot targets and leave only the service trial mount point.
rm -rf "$root/usr/share/cmcc-speaker-ui" "$root/usr/share/licenses/cmcc-speaker-ui"
mkdir -p "$root/usr/share/cmcc-speaker-ui"
grep -aqF /usr/bin/cmcc-kws "$root/usr/bin/linux-voice-assistant-cpp"
grep -aqF 2026.12.1 "$root/usr/bin/linux-voice-assistant-cpp"

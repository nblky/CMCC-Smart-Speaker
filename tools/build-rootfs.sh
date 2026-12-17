#!/bin/sh
set -eu
buildroot=$(awk '$2 ~ /^buildroot-[0-9]/ { sub(/\.tar\.xz$/, "", $2); print $2 }' /project/tools/sources.lock)
export CMCC_BUILDROOT_VERSION=${buildroot#buildroot-}
src=/build/$buildroot
board=${1:-cmcc-s1}
case "$board" in cmcc-s1|cmcc-sl1|mini-s1) ;; *) exit 2 ;; esac
out=/build/$board
# Buildroot passes BR2_JLEVEL separately to CMake sub-builds.
export MAKEFLAGS="${MAKEFLAGS:-} BR2_JLEVEL=${JOBS:-8}"
images=${CMCC_ROOTFS_IMAGES:-/project/out/$board/rootfs}
mkdir -p "$out" "$images"
if [ ! -d "$src" ]; then
    tar -xJf "/project/.cache/sources/$buildroot.tar.xz" -C /build
fi
if [ "$board" != mini-s1 ] && [ ! -x /build/toolchain/bin/aarch64-none-linux-gnu-gcc ]; then
    archive=/project/.cache/sources/$(awk '$2 ~ /^arm-gnu-toolchain-/ {print $2}' /project/tools/sources.lock)
    unpack=$(mktemp -d /build/toolchain.XXXXXX)
    trap 'rm -rf "$unpack"' EXIT
    tar -xJf "$archive" --strip-components=1 -C "$unpack"
    mv "$unpack" /build/toolchain
    trap - EXIT
fi
sh /project/tools/defconfig.sh "$board" > "$out/cmcc_defconfig"
make -C "$src" O="$out" BR2_EXTERNAL=/project BR2_DEFCONFIG="$out/cmcc_defconfig" defconfig
cp "$out/cmcc_defconfig" "$images/defconfig"
for option in CMCC_WEB CMCC_DLNA LIBUPNP CMCC_AIRPLAY CMCC_NQPTP BLUEZ5_UTILS_PLUGINS_AUDIO BLUEZ_ALSA FFMPEG_FFMPEG; do
    grep -qx "BR2_PACKAGE_$option=y" "$out/.config" || { echo "Missing required package $option" >&2; exit 1; }
done
# Kconfig stamps only track mtimes, not a change in the list of fragments.
busybox_input=$({
    grep '^BR2_PACKAGE_BUSYBOX_CONFIG_FRAGMENT_FILES=' "$out/.config"
    sha256sum /project/boards/common/busybox.fragment "/project/boards/$board/busybox.fragment"
} | sha256sum)
if [ "$busybox_input" != "$(cat "$out/busybox.input" 2>/dev/null || :)" ]; then
    make -C "$out" busybox-dirclean
    printf '%s\n' "$busybox_input" > "$out/busybox.input"
fi
# Reapply downstream patches when reusing a Docker build volume.
soup_input=$({ cat /project/boards/common/patches/gst1-plugins-good/*.patch
    grep '^BR2_PACKAGE_GST1_PLUGINS_GOOD_PLUGIN_' "$out/.config"
} | sha256sum)
if [ "$soup_input" != "$(cat "$out/gst1-plugins-good.input" 2>/dev/null || :)" ]; then
    make -C "$out" gst1-plugins-good-dirclean
    printf '%s\n' "$soup_input" > "$out/gst1-plugins-good.input"
fi
aplay_input=$(cat /project/boards/common/patches/bluez-alsa/*.patch | sha256sum)
if [ "$aplay_input" != "$(cat "$out/bluez-alsa.input" 2>/dev/null || :)" ]; then
    make -C "$out" bluez-alsa-dirclean
    printf '%s\n' "$aplay_input" > "$out/bluez-alsa.input"
fi
for pkg in cmcc-dlna cmcc-airplay cmcc-nqptp linux-voice-assistant-cpp sendspin-cpp tr-afe; do
    option=$(printf %s "$pkg" | tr 'a-z-' 'A-Z_')
    grep -qx "BR2_PACKAGE_$option=y" "$out/.config" || continue
    # Include ordered series, local headers, package rules and patch filenames.
    digest=$(cd "/project/package/$pkg" && {
        find . -type f ! -name '.*' -print0 | sort -z | xargs -0 sha256sum
        if [ "$pkg" = cmcc-airplay ]; then sha256sum ../cmcc-dlna/cmcc-*.h; fi
    } | sha256sum)
    if [ "$digest" != "$(cat "$out/$pkg.input" 2>/dev/null || :)" ]; then
        make -C "$out" "$pkg-dirclean"
        printf '%s\n' "$digest" > "$out/$pkg.input"
    fi
done
if [ -d "$out/build/cmcc-factory-wake-1" ] && ! cmp -s /project/app/factory-wake/listen.c "$out/build/cmcc-factory-wake-1/listen.c"; then
    make -C "$out" cmcc-factory-wake-dirclean
fi
if [ -d "$out/build/cmcc-sherpa-wake-1" ] && { ! cmp -s /project/app/sherpa-wake/daemon.c "$out/build/cmcc-sherpa-wake-1/daemon.c" || ! cmp -s /project/app/sherpa-wake/bridge.c "$out/build/cmcc-sherpa-wake-1/bridge.c" || ! cmp -s /project/app/sherpa-wake/make-pinyin.py "$out/build/cmcc-sherpa-wake-1/make-pinyin.py"; }; then
    make -C "$out" cmcc-sherpa-wake-dirclean
fi
# Buildroot keeps the previous FFmpeg configuration across defconfig changes.
codec_input=$({ cat /project/boards/common/patches/ffmpeg/*.patch
    grep '^BR2_PACKAGE_FFMPEG_' "$out/.config"
} | sha256sum)
if [ "$codec_input" != "$(cat "$out/ffmpeg.input" 2>/dev/null || :)" ]; then
    make -C "$out" ffmpeg-dirclean
    printf '%s\n' "$codec_input" > "$out/ffmpeg.input"
fi
libav_input=$(cat /project/boards/common/patches/gst1-libav/*.patch | sha256sum)
if [ "$libav_input" != "$(cat "$out/gst1-libav.input" 2>/dev/null || :)" ]; then
    make -C "$out" gst1-libav-dirclean
    printf '%s\n' "$libav_input" > "$out/gst1-libav.input"
fi
# Re-sync from scratch so deleted Go sources and embedded pages cannot survive a rename.
make -C "$out" cmcc-web-dirclean
bluez_input=$(cat /project/boards/common/patches/bluez5_utils/*.patch | sha256sum)
if [ "$bluez_input" != "$(cat "$out/bluez.input" 2>/dev/null || :)" ]; then
    make -C "$out" bluez5_utils-dirclean
    printf '%s\n' "$bluez_input" > "$out/bluez.input"
else
    for plugins in "$out"/build/bluez5_utils-*/src/builtin.h; do
        if [ -f "$plugins" ] && ! grep -q '__bluetooth_builtin_a2dp' "$plugins"; then
            make -C "$out" bluez5_utils-dirclean
        fi
    done
fi
if [ "$board" = cmcc-sl1 ]; then
    make -C "$out" -j "${JOBS:-8}" BR2_DL_DIR=/downloads
    cp "$out/images/rootfs.squashfs" "$out/.config" "$images/"
    exit
fi
if [ "$board" = mini-s1 ]; then
    make -C "$out" -j "${JOBS:-8}" BR2_DL_DIR=/downloads
    cp "$out/images/rootfs.cpio" "$out/images/rootfs.ubifs" "$out/.config" "$images/"
    exit
fi
# A 64 MiB XZ dictionary exhausts the S1 during full initramfs extraction.
make -C "$out" -j "${JOBS:-9}" BR2_DL_DIR=/downloads \
    ROOTFS_CPIO_COMPRESS_CMD='xz -C crc32 -c --lzma2=preset=9,dict=8MiB'
cp "$out/images/rootfs.cpio.xz" "$out/images/rootfs.ubi" "$out/images/rootfs.ubifs" "$out/.config" "$images/"

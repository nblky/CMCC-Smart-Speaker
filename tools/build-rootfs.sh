#!/bin/sh
set -eu
buildroot=buildroot-2026.02.3
src=/build/$buildroot
board=${1:-cmcc-s1}
case "$board" in cmcc-s1|cmcc-sl1|mini-s1) ;; *) exit 2 ;; esac
config=$(echo "$board" | tr - _)_defconfig
out=/build/$board
# Buildroot passes BR2_JLEVEL separately to CMake sub-builds.
export MAKEFLAGS="${MAKEFLAGS:-} BR2_JLEVEL=${JOBS:-8}"
images=${CMCC_ROOTFS_IMAGES:-/project/out/$board/rootfs}
mkdir -p /build "$images"
if [ ! -d "$src" ]; then
    tar -xJf "/project/.cache/sources/$buildroot.tar.xz" -C /build
fi
if [ "$board" != mini-s1 ] && [ ! -x /build/toolchain/bin/aarch64-none-linux-gnu-gcc ]; then
    archive=/project/.cache/sources/arm-gnu-toolchain-14.3.rel1-aarch64-aarch64-none-linux-gnu.tar.xz
    unpack=$(mktemp -d /build/toolchain.XXXXXX)
    trap 'rm -rf "$unpack"' EXIT
    tar -xJf "$archive" --strip-components=1 -C "$unpack"
    mv "$unpack" /build/toolchain
    trap - EXIT
fi
if [ ! -f "$out/.config" ] || ! cmp -s /project/configs/$config "$out/$config.input" ||
   ! cmp -s /project/package/cmcc-dlna/Config.in "$out/dlna-config.input"; then
    make -C "$src" O="$out" BR2_EXTERNAL=/project "$config"
    cp /project/configs/$config "$out/$config.input"
    cp /project/package/cmcc-dlna/Config.in "$out/dlna-config.input"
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
dlna_input=$(cat /project/package/cmcc-dlna/patches/series /project/package/cmcc-dlna/patches/*.patch | sha256sum)
if [ "$dlna_input" != "$(cat "$out/dlna.input" 2>/dev/null || :)" ]; then
    make -C "$out" cmcc-dlna-dirclean
    printf '%s\n' "$dlna_input" > "$out/dlna.input"
fi
if [ "$board" != mini-s1 ]; then
    voice_input=$(cat /project/package/linux-voice-assistant-cpp/*.patch | sha256sum)
    if [ -d "$(echo "$out"/build/linux-voice-assistant-cpp-*)" ] && [ "$voice_input" != "$(cat "$out/voice.input" 2>/dev/null || :)" ]; then
        make -C "$out" linux-voice-assistant-cpp-dirclean
    fi
    printf '%s\n' "$voice_input" > "$out/voice.input"
fi
if [ -d "$out/build/cmcc-factory-wake-1" ] && ! cmp -s /project/app/factory-wake/listen.c "$out/build/cmcc-factory-wake-1/listen.c"; then
    make -C "$out" cmcc-factory-wake-dirclean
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
if [ -d "$out/build/cmcc-web-1" ]; then
    make -C "$out" -j "${JOBS:-9}" BR2_DL_DIR=/downloads cmcc-web-rebuild
fi
if [ "$board" = cmcc-sl1 ]; then
    make -C "$out" -j "${JOBS:-8}" BR2_DL_DIR=/downloads
    cp "$out/images/rootfs.squashfs" "$out/.config" "$images/"
    exit
fi
if [ "$board" = mini-s1 ]; then
    bluez_input=$(cat /project/boards/common/patches/bluez5_utils/*.patch | sha256sum)
    if [ "$bluez_input" != "$(cat "$out/bluez.input" 2>/dev/null || :)" ]; then
        make -C "$out" BR2_DL_DIR=/downloads bluez5_utils-dirclean
    else
        # BlueZ's generated plugin table can survive a reconfigure.
        for plugins in "$out"/build/bluez5_utils-*/src/builtin.h; do
            if [ -f "$plugins" ] && grep -qx 'BR2_PACKAGE_BLUEZ5_UTILS_PLUGINS_AUDIO=y' "$out/.config" &&
                ! grep -q '__bluetooth_builtin_a2dp' "$plugins"; then
                make -C "$out" BR2_DL_DIR=/downloads bluez5_utils-dirclean
            fi
        done
    fi
    make -C "$out" -j "${JOBS:-8}" BR2_DL_DIR=/downloads
    printf '%s\n' "$bluez_input" > "$out/bluez.input"
    cp "$out/images/rootfs.cpio" "$out/images/rootfs.ubifs" "$out/.config" "$images/"
    exit
fi
# A 64 MiB XZ dictionary exhausts the S1 during full initramfs extraction.
make -C "$out" -j "${JOBS:-9}" BR2_DL_DIR=/downloads \
    ROOTFS_CPIO_COMPRESS_CMD='xz -C crc32 -c --lzma2=preset=9,dict=8MiB'
cp "$out/images/rootfs.cpio.xz" "$out/images/rootfs.ubi" "$out/images/rootfs.ubifs" "$out/.config" "$images/"

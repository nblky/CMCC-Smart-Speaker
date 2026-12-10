#!/bin/sh
set -eu
root=$1
board=$BR2_EXTERNAL_CMCC_SPEAKER_PATH/boards/cmcc-sl1
fw=$board/firmware
kernel=$BR2_EXTERNAL_CMCC_SPEAKER_PATH/out/cmcc-sl1/kernel
assets=$BR2_EXTERNAL_CMCC_SPEAKER_PATH/.cache/sl1-bsp
cc=$HOST_DIR/bin/aarch64-none-linux-gnu-gcc
mkdir -p "$root/var/lib/pulse" "$root/var/lib/bluetooth" "$root"/lib/firmware/sl1 "$root"/lib/modules "$root"/opt/sl1-voice/sounds "$root"/mnt/sl1-userdata "$root"/usr/lib/alsa-lib
install -m 644 "$kernel"/modules/*.ko "$root/lib/modules/"
install -m 644 "$assets"/firmware/* "$root/lib/firmware/"
for record in WIFI BT_Addr; do ln -snf "/run/sl1-radio-nvram/$record" "$root/lib/firmware/sl1/$record"; done
install -m 644 "$assets"/sounds/* "$root/opt/sl1-voice/sounds/"
for name in usb-network usb-login prepare-settings sl1-radio-nvram; do
    install -m 755 "$fw/$name" "$root/usr/sbin/"
done
install -m 755 "$fw/webui/provision-ap" "$root/opt/sl1-web/"
install -m 755 "$fw/voice/play-pause" "$root/opt/sl1-voice/"
# Buildroot's system ALSA runtime resolves both panel programs and the EQ plugin.
for name in sl1-panel sl1-keytone; do "$cc" -Os -DCMCC_USER_EQ -I"$BR2_EXTERNAL_CMCC_SPEAKER_PATH/app/webui/pcm" "$fw/voice/$name.c" -lm -o "$root/usr/bin/$name"; done
"$cc" -Os -shared -fPIC -DPIC "$fw/media/pcm-sl1media.c" -lasound -lm -o "$root/usr/lib/alsa-lib/libasound_module_pcm_sl1media.so"
export PKG_CONFIG_SYSROOT_DIR="$STAGING_DIR" PKG_CONFIG_LIBDIR="$STAGING_DIR/usr/lib/pkgconfig"
"$cc" -Os "$fw/airplay/sl1-airplay-keys.c" $("$HOST_DIR/bin/pkg-config" --cflags --libs gio-2.0) -lm -o "$root/usr/bin/sl1-airplay-keys"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 "$HOST_DIR/bin/go" build -trimpath -ldflags="-s -w" -o "$root/usr/bin/sl1-bt-volume" "$fw/bluetooth/volume/main.go"

test "$(wc -c </sl1-release.pub)" -eq 32
install -m 0644 /sl1-release.pub "$root/etc/cmcc-sl1-upgrade.pub"
printf '%s\n' "$SL1_VERSION" >"$root/etc/sl1/release"

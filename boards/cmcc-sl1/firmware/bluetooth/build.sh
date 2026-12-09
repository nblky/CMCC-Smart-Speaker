#!/bin/sh
# Build the ARM64 userspace overlay for the SL1 A2DP sink.
set -eu
out=${1:?output directory required}
mkdir -p "$out"
out=$(cd "$out" && pwd)
src=$(CDPATH='' cd -- "$(dirname "$0")" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
"$src/../media/build" "$stage"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o "$stage/sl1-bt-volume" "$src/volume/main.go"
docker run --rm -v "$stage:/stage:ro" --platform linux/arm64 -v "$out:/out" -v "$src:/src:ro" alpine:3.22 sh -ec '
    apk add --quiet bluez bluez-alsa bluez-alsa-utils dbus alsa-utils
    /src/build-bluez /usr/lib/bluetooth/bluetoothd
    root=/tmp/sl1
    for exe in /usr/lib/bluetooth/bluetoothd /usr/bin/bluetoothctl /usr/bin/bluealsa /usr/bin/bluealsa-aplay /usr/bin/bluealsa-cli /usr/bin/dbus-daemon /usr/bin/dbus-uuidgen /usr/bin/dbus-send /usr/bin/amixer /usr/bin/aplay; do
        install -D -m755 "$exe" "$root$exe"
        ldd "$exe" | awk "\$2 == \"=>\" && \$3 ~ /^\\/usr\\/lib\\// {print \$3}" | while read -r lib; do
            install -D -m755 "$lib" "$root$lib"
        done
    done
    mkdir -p "$root/usr/share/dbus-1/system.d" "$root/etc/bluetooth" "$root/opt/sl1-bt"
    cp /usr/share/dbus-1/system.conf "$root/usr/share/dbus-1/"
    cp /usr/share/dbus-1/system.d/bluetooth.conf /usr/share/dbus-1/system.d/bluealsa.conf "$root/usr/share/dbus-1/system.d/"
    cp /src/main.conf "$root/etc/bluetooth/"
    install -m755 /src/start "$root/opt/sl1-bt/"
    install -m755 /stage/sl1-bt-volume "$root/opt/sl1-bt/"
    cp /stage/libasound_module_pcm_sl1media.so "$root/opt/sl1-bt/"
    cp /src/asound.conf "$root/opt/sl1-bt/"
    cd "$root"
    tar -czf /out/sl1-a2dp.tgz .
'

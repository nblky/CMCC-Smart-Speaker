#!/bin/sh
# Run in the Linux/arm64 mtd-utils builder, with an optional owner-supplied SHA-512 crypt hash.
set -eu
test "$(uname -m)" = aarch64
src=$(cd "$(dirname "$0")" && pwd)
case "$#" in
    1) hash=$(cat "$src/nand/console.hash"); dest=$1 ;;
    2) hash=$(cat "$1"); dest=$2
       printf '%s\n' "$hash" | grep -Eq '^\$6\$[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{86}$' ;;
    *) echo 'Usage: build-rootfs.sh [HASH_FILE] OUTPUT_DIR' >&2; exit 2 ;;
esac
mkdir -p "$dest"
out=$(cd "$dest" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/root"
cd "$tmp/root"
mkdir -p bin sbin usr/bin usr/sbin lib etc/init.d dev proc sys run tmp root
chmod 700 root
chmod 1777 tmp
install -m 755 /bin/busybox bin/busybox
cp /lib/ld-musl-aarch64.so.1 lib/
ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
/bin/busybox --list-full | while read -r name; do
    [ "$name" = bin/busybox ] || ln -s /bin/busybox "$name"
done
ln -s /sbin/init init
install -m 755 "$src/rcS" etc/init.d/rcS
install -m 755 "$src/usb-network" usr/sbin/usb-network
install -m 755 "$src/usb-login" usr/sbin/usb-login
install -m 755 "$src/save-boot-log" usr/sbin/save-boot-log
install -m 755 "$src/sl1-radio-nvram" usr/sbin/sl1-radio-nvram
mkdir -p lib/firmware/sl1
ln -s /run/sl1-radio-nvram/WIFI lib/firmware/sl1/WIFI
echo 'root:x:0:0:CMCC SL1 administrator:/root:/bin/sh' > etc/passwd
echo 'root:x:0:' > etc/group
(umask 077; printf 'root:%s:19000:0:99999:7:::\n' "$hash" > etc/shadow)
printf '%s\n' console ttyAMA0 ttyGS0 > etc/securetty
echo 'CMCC SL1 custom Linux 1' > etc/issue
printf '%s\n' 'NAME="CMCC SL1 Linux"' 'ID=cmcc-sl1' 'VERSION_ID=1' > etc/os-release
cat > etc/inittab <<'TAB'
::sysinit:/etc/init.d/rcS
::respawn:/sbin/getty -L 115200 console vt100
::respawn:/usr/sbin/usb-login
::shutdown:/bin/umount -a -r
TAB
mknod -m 600 dev/console c 5 1
mknod -m 666 dev/null c 1 3
if [ -n "${SL1_VOICE_OVERLAY:-}" ]; then
    test -x "$SL1_VOICE_OVERLAY/opt/sl1-voice/start"
    mkdir -p opt
    cp -a "$SL1_VOICE_OVERLAY/opt/sl1-voice" opt/
fi
if [ -n "${SL1_WEB_OVERLAY:-}" ]; then
    test -x "$SL1_WEB_OVERLAY/opt/cmcc-web/sl1-web"
    mkdir -p opt
    cp -a "$SL1_WEB_OVERLAY/opt/cmcc-web" opt/
    if [ -n "${SL1_WIFI_TOOLS:-}" ]; then tar -xzf "$SL1_WIFI_TOOLS"; fi
    if [ -n "${SL1_BLUEZ_TOOLS:-}" ]; then tar -xzf "$SL1_BLUEZ_TOOLS" ./usr; fi
    if [ -n "${SL1_BT_NAME_FILE:-}" ]; then
        mkdir -p etc/sl1
        install -m 644 "$SL1_BT_NAME_FILE" etc/sl1/bluetooth-name
    fi
    if [ -x opt/sl1-web/busybox-extras ] && [ ! -e usr/sbin/udhcpd ]; then
        ln -s /opt/cmcc-web/busybox-extras usr/sbin/udhcpd
    fi
fi
if [ -n "${SL1_A2DP_TOOLS:-}" ]; then tar -xzf "$SL1_A2DP_TOOLS"; fi
find . | sort | cpio -o -H newc > "$tmp/rootfs.cpio"
mkfs.ubifs -r . -m 2048 -e 126976 -c 360 -x lzo -F -o "$tmp/rootfs.ubifs"
cat > "$tmp/ubi.cfg" <<CFG
[root]
mode=ubi
image=$tmp/rootfs.ubifs
vol_id=0
vol_type=dynamic
vol_size=33140736
vol_name=aud8516p1v2-consys-slc-128-rootfs
vol_flags=autoresize
CFG
ubinize -o "$tmp/ROOTFS1-custom.ubi" -m 2048 -p 131072 -s 2048 -O 2048 "$tmp/ubi.cfg"
test "$(wc -c < "$tmp/ROOTFS1-custom.ubi")" -le 47185920
cp "$tmp/rootfs.cpio" "$tmp/ROOTFS1-custom.ubi" "$out/"

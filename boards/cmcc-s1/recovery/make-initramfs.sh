#!/bin/sh
set -eu
board=${2:-cmcc-s1}
installer=${3:-}
usb_ethernet=${4:-ncm}
target=/build/$board/target
case "$board" in
    cmcc-s1) key=cmcc-s1-upgrade.pub; loader=ld-linux-aarch64.so.1; upgrade=/build/cmcc-s1-upgrade ;;
    mini-s1) key=cmcc-mini-s1-upgrade.pub; loader=ld-musl-mipsel.so.1; upgrade=/out/cmcc-s1-upgrade ;;
    *) exit 2 ;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
root=$work/root
mkdir -p "$root/bin" "$root/sbin" "$root/lib" "$root/proc" "$root/sys" "$root/dev" \
    "$root/etc" "$root/run/cmcc-s1-data" "$root/run/cmcc-mini-s1-data"
ln -s lib "$root/lib64"
install -m 0755 "$target/bin/busybox" "$root/bin/busybox"
init="/project/boards/$board/recovery/init"
if [ -n "$installer" ]; then
    [ "$board" = mini-s1 ]
    init=/project/boards/mini-s1/installer/init
    install -m 0644 "$installer" "$root/etc/minis1-recovery.uImage"
fi
install -m 0755 "$init" "$root/init"
install -m 0755 "$upgrade" "$root/sbin/cmcc-s1-upgrade"
install -m 0644 "/$key" "$root/etc/$key"
for name in sh mount mountpoint cat grep sync umount reboot; do
    ln -s busybox "$root/bin/$name"
done
for name in ubiattach ubiupdatevol nanddump nandwrite flash_erase; do
    bin=$(find "$target/sbin" "$target/usr/sbin" "$target/usr/bin" -maxdepth 1 -type f -name "$name" -print -quit)
    [ -n "$bin" ]
    install -m 0755 "$bin" "$root/sbin/$name"
done
# The Buildroot binaries use the same dynamic loader and target libraries.
for name in "$loader" libc.so.6 libm.so.6 libresolv.so.2 libgcc_s.so.1; do
    if [ -e "$target/lib/$name" ]; then
        cp -L "$target/lib/$name" "$root/lib/$name"
    fi
done
for bin in "$root/bin/busybox" "$root/sbin/"*; do
    for lib in $(readelf -d "$bin" | awk -F'[][]' '/NEEDED/{ print $2 }'); do
        [ -e "$root/lib/$lib" ] && continue
        source="$target/lib/$lib"
        [ -e "$source" ] || source="$target/usr/lib/$lib"
        install -m 0755 "$source" "$root/lib/$lib"
    done
done
if [ "$board" = cmcc-s1 ]; then
    chroot "$root" /bin/sh -c "/sbin/nanddump --version && /sbin/ubiupdatevol --version" >/dev/null
else
    test -f "$root/lib/$loader"
    for bin in "$root/bin/busybox" "$root/sbin/"*; do
        readelf -h "$bin" | grep 'Machine:.*MIPS' >/dev/null
    done
    mkdir -p "$root/etc/default" "$root/tmp" "$root/usr/sbin"
    install -m 0644 "$target/etc/default/cmcc-web" "$root/etc/default/cmcc-web"
    case "$usb_ethernet" in ncm|ecm) ;; *) exit 2 ;; esac
    printf '\nexport CMCC_USB_ETHERNET=%s\n' "$usb_ethernet" >> "$root/etc/default/cmcc-web"
    install -m 0755 /project/boards/mini-s1/rootfs-overlay/etc/init.d/S39minis1-usb "$root/sbin/minis1-usb"
    for name in df dmesg ip ln mkdir mktemp mv rm sed start-stop-daemon; do
        ln -s busybox "$root/bin/$name"
    done
    ln -s ../../bin/busybox "$root/usr/sbin/udhcpd"
fi
(cd "$root" && find . -print0 | cpio --null -o -H newc --owner=0:0 2>/dev/null | gzip -n -9) > "$1"

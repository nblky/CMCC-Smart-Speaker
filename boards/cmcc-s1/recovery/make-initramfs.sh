#!/bin/sh
set -eu
target=/build/cmcc-s1/target
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
root=$work/root
mkdir -p "$root/bin" "$root/sbin" "$root/lib" "$root/proc" "$root/sys" "$root/dev" \
    "$root/etc" "$root/run/cmcc-s1-data"
ln -s lib "$root/lib64"
install -m 0755 "$target/bin/busybox" "$root/bin/busybox"
install -m 0755 /project/boards/cmcc-s1/recovery/init "$root/init"
install -m 0755 /build/cmcc-s1-upgrade "$root/sbin/cmcc-s1-upgrade"
install -m 0644 /cmcc-s1-upgrade.pub "$root/etc/cmcc-s1-upgrade.pub"
for name in sh mount mountpoint cat grep sync umount reboot; do
    ln -s busybox "$root/bin/$name"
done
for name in ubiattach ubiupdatevol nanddump nandwrite flash_erase; do
    bin=$(find "$target/sbin" "$target/usr/sbin" "$target/usr/bin" -maxdepth 1 -type f -name "$name" -print -quit)
    [ -n "$bin" ]
    install -m 0755 "$bin" "$root/sbin/$name"
done
# The Buildroot binaries use the same dynamic loader and target libraries.
for name in ld-linux-aarch64.so.1 libc.so.6 libm.so.6 libresolv.so.2 libgcc_s.so.1; do
    if [ -e "$target/lib/$name" ]; then
        cp -L "$target/lib/$name" "$root/lib/$name"
    fi
done
for bin in "$root/bin/busybox" "$root/sbin/"*; do
    for lib in $(readelf -d "$bin" | awk -F'[][]' '/NEEDED/{ print $2 }'); do
        [ -e "$root/lib/$lib" ] || install -m 0755 "$target/usr/lib/$lib" "$root/lib/$lib"
    done
done
chroot "$root" /bin/sh -c "/sbin/nanddump --version && /sbin/ubiupdatevol --version" >/dev/null
(cd "$root" && find . -print0 | cpio --null -o -H newc --owner=0:0 2>/dev/null | gzip -n -9) > "$1"

#!/bin/sh
# Run the release web service and both upload requests against disposable NAND.
set -eu
board=$(cd "$(dirname "$0")" && pwd)
out=$(cd "${1:-$board/../../out/cmcc-sl1}" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
root_image="$out/firmware/ROOTFS2.ubi"
package="$out/firmware/CMCC-SL1-ab-update.tar.gz"
mode=release
if [ "$#" -eq 3 ]; then
    root_image=$2
    package=$3
    mode=transition
fi
test -s "$root_image" && test -s "$package"
printf '%s\n' "$mode" >"$tmp/mode"
cat > "$tmp/init" <<'GUEST'
#!/bin/busybox sh
set -eu
/bin/busybox --install -s /bin
export PATH=/sbin:/bin
trap 'poweroff -f' EXIT
mount -t devtmpfs none /dev
mount -t proc none /proc
test "$(cat /proc/sys/kernel/osrelease)" = "$(uname -r)"
test "$(cat /proc/sys/kernel/version)" = "$(uname -v)"
kernel="Linux $(uname -r) $(uname -v)"
mount -t sysfs none /sys
ip link set lo up
# nandsim exposes real partition offsets and sizes. Give these virtual partitions
# the DT labels and active-slot write protection the SL1 bootloader supplies.
slot=$(cat /slot)
mkdir /attrs /dt /dt/chosen
printf 'cmcc,sl1\000mediatek,mt8516\000' >/dt/compatible
printf '\000\000\000\000' >/dt/chosen/cmcc,ab-trial
case "$slot" in
    1) printf '\000\000\000\001' >/dt/chosen/cmcc,ab-slot; active=6; inactive=7;;
    2) printf '\000\000\000\002' >/dt/chosen/cmcc,ab-slot; active=7; inactive=6;;
esac
mount --bind /dt /sys/firmware/devicetree/base
for pair in 1:BOOTIMG1 2:BOOTIMG2 4:SL1-BOOTCTRL 6:ROOTFS1 7:ROOTFS2 8:USRDATA; do
    num=${pair%:*}
    echo "${pair#*:}" >"/attrs/name$num"
    mount --bind "/attrs/name$num" "/sys/class/mtd/mtd$num/name"
done
echo 0x0 >/attrs/readonly
echo "root=/dev/ubiblock0_0 ubi.mtd=ROOTFS$slot,2048" >/attrs/cmdline
mount --bind /attrs/cmdline /proc/cmdline
if [ "$slot" = 1 ]; then
    nandwrite -p /dev/mtd4 /confirmed-a
    nandwrite -p -s 131072 /dev/mtd4 /confirmed-b
fi
test "$(cat /sys/block/vda/ro)" = 1
test "$(cat /sys/block/vdb/ro)" = 1
root=/dev/vda
pkg=/dev/vdb
if [ "$(cat /sys/block/vda/size)" != "$(cat /root-sectors)" ]; then root=/dev/vdb; pkg=/dev/vda; fi
dd if="$root" of=/tmp/root.ubi bs=131072
ubiformat "/dev/mtd$active" -q -y -O 2048 -f /tmp/root.ubi
rm /tmp/root.ubi
ubiattach /dev/ubi_ctrl -m "$active" -O 2048
ubiblock --create /dev/ubi0_0
mount -t squashfs -o ro /dev/ubiblock0_0 /rootfs
for num in "$slot" "$active"; do mount --bind /attrs/readonly "/sys/class/mtd/mtd$num/flags"; done

for d in dev proc sys; do mount -o rbind "/$d" "/rootfs/$d"; done
mount -t tmpfs none /rootfs/run
mount -t tmpfs none /rootfs/tmp
head -c "$(cat /package-size)" "$pkg" >/tmp/update.tar.gz
# Serve from the actual target root. Only suppress reboot in this test guest.
mount -t tmpfs none /rootfs/sbin
for cmd in /bin/*; do ln -s /bin/busybox "/rootfs/sbin/${cmd##*/}"; done
rm -f /rootfs/sbin/reboot
ln -s /bin/true /rootfs/sbin/reboot
# Exercise the release settings mount on a separate disposable UBI volume.
ubiattach /dev/ubi_ctrl -m 8 -d 1 -O 2048
chroot /rootfs /usr/sbin/ubimkvol /dev/ubi1 -n 0 -N useradata -m
mkdir -p /rootfs/run/cmcc-web
if [ "$(cat /mode)" = transition ]; then
    test -s /rootfs/etc/cmcc-sl1-upgrade.pub
    chroot /rootfs /usr/sbin/prepare-settings
    test -f /rootfs/run/cmcc-settings-ready
else
test ! -e /rootfs/etc/cmcc-sl1-upgrade.pub
base=/rootfs/mnt/sl1-userdata
mount -t ubifs ubi1:useradata "$base"
mkdir -p "$base/cmcc-sl1-settings/bluetooth"
touch "$base/cmcc-sl1-settings/wpa.conf" "$base/cmcc-sl1-settings/bluetooth/old-bond"
umount "$base"
chroot /rootfs /usr/sbin/prepare-settings
test -f /rootfs/run/cmcc-settings-ready
test ! -e /rootfs/run/cmcc-config/wpa.conf
test ! -e /rootfs/var/lib/bluetooth/old-bond
test -f "$base/cmcc-sl1-settings/wpa.conf"
touch /rootfs/run/cmcc-config/new-setting
# Make sure snapshots survive a real unmount, not just a restart of cmcc-web.
diag() { chroot /rootfs /usr/sbin/cmcc-diagnostics "$1"; }
diag save
diag check-boot
umount /rootfs/var/lib/bluetooth
umount /rootfs/run/cmcc-config
umount /rootfs/mnt/sl1-userdata
rm /rootfs/run/cmcc-settings-ready
if diag save; then exit 1; fi
chroot /rootfs /usr/sbin/prepare-settings
test -f /rootfs/run/cmcc-config/new-setting
diag export >/tmp/report
grep -Fq "$kernel" /tmp/report
grep -Fq '[diagnostic.txt]' /tmp/report
if [ "$(cat /rootfs/etc/cmcc-profile)" = dev ]; then
    grep -Fq '[boot-fault.txt]' /tmp/report
    grep -Fq 'web service not running' /tmp/report
else
    test ! -e /rootfs/run/cmcc-config/boot-fault.txt
fi
# Verify a settings-only reset on this disposable USRDATA volume.
base=/rootfs/mnt/sl1-userdata
touch "$base/factory-record" /rootfs/run/cmcc-config/old-setting
printf 'pending\n' >"$base/.cmcc-settings-v2-reset"
umount /rootfs/var/lib/bluetooth
umount /rootfs/run/cmcc-config
umount "$base"
chroot /rootfs /usr/sbin/prepare-settings
test -f "$base/factory-record"
test ! -e "$base/.cmcc-settings-v2-reset"
test -f "$base/cmcc-sl1-settings/bluetooth/old-bond"
test ! -e /rootfs/run/cmcc-config/new-setting
test ! -e /rootfs/run/cmcc-config/old-setting
test ! -e /rootfs/run/cmcc-config/diagnostic.txt
test ! -e /rootfs/run/cmcc-config/boot-fault.txt
fi

start_web() {
chroot /rootfs /bin/sh -c '
    . /etc/default/cmcc-web
    export PATH=/usr/sbin:/usr/bin:/sbin:/bin
    export CMCC_USB_IP=127.0.0.1 CMCC_USB_PEER=127.0.0.1
    exec /usr/bin/cmcc-web' >/rootfs/tmp/web.log 2>&1 &
web=$!
}
start_web
for i in $(seq 1 30); do wget -qO /tmp/status http://127.0.0.1/api/firmware-status && break; sleep .2; done
cat /tmp/status
grep -Fq "\"kernel\":\"$kernel\"" /tmp/status
grep -q '"installReady":true' /tmp/status
upload() {
    {
        printf 'POST /api/%s HTTP/1.1\r\nHost: 127.0.0.1\r\nX-CMCC-Request: 1\r\nContent-Type: application/octet-stream\r\nContent-Length: %s\r\nConnection: close\r\n\r\n' "$2" "$(wc -c < "$1")"
        cat "$1"
    } | nc 127.0.0.1 80 >/tmp/result
    cat /tmp/result
    grep -q '^HTTP/1.1 20' /tmp/result || { cat /rootfs/tmp/web.log; return 1; }
}
if [ "$slot" = 2 ]; then
    # Foreign data beyond the control pages must block first-time adoption.
    nandwrite -p -s 2048 /dev/mtd4 /confirmed-a
    wget -qO /tmp/status http://127.0.0.1/api/firmware-status
    grep -q 'unrecognized data in SL1-BOOTCTRL' /tmp/status
    grep -q '"installReady":false' /tmp/status
    flash_erase /dev/mtd4 0 1
fi
base=$(sha256sum "/dev/mtd${active}ro" "/dev/mtd${slot}ro")
upload /tmp/update.tar.gz firmware-stage
id=$(sed -n 's/.*"id":"\([a-f0-9]*\)".*/\1/p' /tmp/result)
test "${#id}" = 64
# Interrupt the second transfer after the manifest and some root data.
head -c 196608 /tmp/update.tar.gz >/tmp/short
if upload /tmp/short "firmware-install?id=$id"; then exit 1; fi
test "$base" = "$(sha256sum "/dev/mtd${active}ro" "/dev/mtd${slot}ro")"
dd if=/dev/mtd4ro bs=2048 skip=128 count=1 | cmp - /blank-page
upload /tmp/update.tar.gz firmware-stage
upload /tmp/update.tar.gz "firmware-install?id=$id"
test "$base" = "$(sha256sum "/dev/mtd${active}ro" "/dev/mtd${slot}ro")"
dd if=/dev/mtd4ro of=/tmp/trial bs=2048 skip=128 count=1
cmp /tmp/trial /expected-trial
dd if=/dev/mtd4ro bs=2048 skip=64 count=1 | cmp - /confirmed-b
if [ "$slot" = 1 ]; then
    dd if=/dev/mtd4ro bs=2048 count=1 | cmp - /confirmed-a
fi
ubiattach /dev/ubi_ctrl -d 5 -m "$inactive" -O 2048
test "$(sha256sum /dev/ubi5_0 | cut -d' ' -f1)" = "$(cat /root-digest)"
if [ "$slot" = 1 ]; then
    # This guest is already mounted from A. Model the first B -> A handoff:
    # U-Boot consumed the trial and B is still the confirmed default.
    kill "$web"
    wait "$web" || :
    flash_erase /dev/mtd4 0 3
    nandwrite -p -s 131072 /dev/mtd4 /confirmed-b
    printf '\000\000\000\001' >/dt/chosen/cmcc,ab-trial
    : >/dev/watchdog0
    # First simulate an unavailable settings volume. It must never confirm.
    mv /rootfs/run/cmcc-settings-ready /rootfs/run/ready.saved
    start_web
    for i in $(seq 1 30); do wget -qO /tmp/status http://127.0.0.1/api/firmware-status && break; sleep .2; done
    grep -q '"settingsPersistent":false' /tmp/status
    test ! -s /dev/watchdog0
    dd if=/dev/mtd4ro bs=2048 count=1 | cmp - /blank-page
    kill "$web"
    wait "$web" || :
    mv /rootfs/run/ready.saved /rootfs/run/cmcc-settings-ready
    start_web
    for i in $(seq 1 60); do [ "$(cat /dev/watchdog0)" = V ] && break; sleep .2; done
    test "$(cat /dev/watchdog0)" = V || { cat /rootfs/tmp/web.log; exit 1; }
    dd if=/dev/mtd4ro of=/tmp/accepted bs=2048 count=1
    cmp /tmp/accepted /expected-accepted
    echo SL1_AB_HEALTH_CONFIRMED
fi
echo SL1_AB_WEB_WRITE_VERIFIED
GUEST
chmod +x "$tmp/init"
echo "$(( $(wc -c < "$root_image") / 512 ))" >"$tmp/root-sectors"
echo "$(( $(wc -c < "$package") ))" >"$tmp/package-size"
shasum -a 256 "$out/rootfs/rootfs.squashfs" | cut -d' ' -f1 >"$tmp/root-digest"
for slot in 2 1; do
    echo "$slot" >"$tmp/slot"
    python3 - "$slot" "$tmp" <<'PY'
import sys, struct, zlib
from pathlib import Path
slot, tmp = int(sys.argv[1]), Path(sys.argv[2])
def page(gen, active):
    data=struct.pack("<III", 0x31424153, gen, active)
    return (data+struct.pack("<I",zlib.crc32(data))).ljust(2048,b"\xff")
(tmp/"expected-trial").write_bytes(page(3 if slot == 1 else 2,3-slot))
(tmp/"confirmed-a").write_bytes(page(2,1))
(tmp/"confirmed-b").write_bytes(page(1,2))
(tmp/"expected-accepted").write_bytes(page(2,1))
(tmp/"blank-page").write_bytes(b"\xff"*2048)
PY
    docker run --rm --network none --platform linux/arm64 -v "$tmp:/out" cmcc-speaker-sl1-ubi:local sh -ec '
        mkdir /stage && cd /stage && mkdir bin sbin dev sys proc tmp rootfs lib
        cp /bin/busybox bin/ && cp /lib/ld-musl-aarch64.so.1 lib/ && ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
        for tool in flash_erase nandwrite ubiattach ubiblock ubiformat ubimkvol; do
            cp "/usr/sbin/$tool" sbin/
        done
        cp /out/init /out/mode /out/slot /out/blank-page /out/root-sectors /out/package-size /out/root-digest /out/confirmed-a /out/confirmed-b /out/expected-accepted /out/expected-trial .
        mknod dev/console c 5 1
        find . | cpio -o -H newc | gzip -1 > /out/init.gz'
    python3 - "$out" "$tmp" "$slot" "$root_image" "$package" "$mode" <<'PY'
import subprocess, sys
from pathlib import Path
out,tmp,slot=Path(sys.argv[1]),Path(sys.argv[2]),sys.argv[3]
# 18 eraseblocks to BOOTIMG1, 46 to BOOTIMG2, 5 past BOOTIMG2
# to private MISC records, 24 past the records to ROOTFS1.
with Path(sys.argv[4]).open("rb") as root, Path(sys.argv[5]).open("rb") as pkg:
    cmd=["qemu-system-aarch64","-M","virt","-cpu","cortex-a53","-m","512M","-nographic","-no-reboot","-nic","none","-monitor","none","-kernel",str(out/"nandsim-Image"),"-initrd",str(tmp/"init.gz"),"-append","console=ttyAMA0 rdinit=/init panic=-1 nandsim.parts=18,46,46,5,3,24,360,360,153 nandsim.id_bytes=0xec,0xf1,0x00,0x95,0x40"]
    for tag,fd in [("root",root.fileno()),("pkg",pkg.fileno())]:
        cmd+=["-drive",f"file=/dev/fd/{fd},if=none,format=raw,readonly=on,id={tag}","-device",f"virtio-blk-device,drive={tag}"]
    p=subprocess.run(cmd,stdin=subprocess.DEVNULL,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,pass_fds=(root.fileno(),pkg.fileno()),timeout=150)
log=p.stdout.decode(errors="replace")
prefix = "ab" if sys.argv[6] == "release" else "ab-transition"
(out/f"{prefix}-from-{slot}.log").write_text(log)
if p.returncode or "SL1_AB_WEB_WRITE_VERIFIED" not in log.splitlines():
    sys.exit(log[-3200:])
print("Verified SL1", sys.argv[6], "web upgrade from slot", slot)
PY
done

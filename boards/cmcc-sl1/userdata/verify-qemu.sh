#!/bin/sh
# Run with a Linux arm64 Image containing built-in virtio-blk, NANDSIM, UBI and UBIFS.
set -eu
if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
    echo 'Usage: verify-qemu.sh TEST_KERNEL IMAGE [devtools|stock|stock-services]' >&2
    exit 2
fi
kernel=$1
image=$2
mode=${3:-devtools}
case "$mode" in devtools|stock|stock-services) ;; *) echo 'Unknown image type' >&2; exit 2 ;; esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/init" <<'INIT'
#!/bin/busybox sh
set -eu
bb=/bin/busybox
$bb mount -t devtmpfs devtmpfs /dev
$bb mount -t proc proc /proc
$bb mount -t sysfs sysfs /sys
test "$($bb cat /sys/class/mtd/mtd0/name)" = 'NAND simulator partition 0'
test "$($bb cat /sys/class/mtd/mtd0/size)" = 20054016
test "$($bb cat /sys/class/mtd/mtd0/writesize)" = 2048
test "$($bb cat /sys/class/mtd/mtd0/erasesize)" = 131072
test "$($bb cat /sys/block/vda/ro)" = 1
$bb dd if=/dev/vda of=/image bs=131072
/sbin/ubiformat /dev/mtd0 -q -y -O 2048 -f /image
/sbin/ubiattach /dev/ubi_ctrl -m 0 -O 2048
test "$($bb cat /sys/class/ubi/ubi0_0/reserved_ebs)" = 129
$bb mount -t ubifs -o ro ubi0:useradata /mnt
cd /mnt
case "$($bb cat /mode)" in
    stock)
        echo '5992127424b85292b22452c6491e0457a14875da37eab2b0ae0284e5f919764b  /image' | $bb sha256sum -c -
        test -n "$($bb ls -A)"
        echo 'Stock root directory readable'
        ;;
    devtools)
        $bb sha256sum -c cmcc-sl1/SHA256SUMS
        test "$($bb cat etc/baseline-version)" = CMCC_SL1-20190420022455-devtools-1
        test -x cmcc-sl1/bin/adbd
        ./cmcc-sl1/bin/dropbearmulti dropbear -V
        ;;
    stock-services)
        $bb sha256sum -c cmcc-sl1/SHA256SUMS
        case "$($bb cat etc/baseline-version)" in
            CMCC_SL1-20190830124003-stock-services-1) ;;
            CMCC_SL1-20190830124003-stock-services-2)
                test -x boot.sh
                test -d autostart.d
                test -f cmcc-sl1/systemd/cmcc-sl1-autostart.service
                ;;
            *) exit 1 ;;
        esac
        test "$($bb cat dingdong/etc/log.txt)" = 1
        test ! -e etc/shadow
        test ! -e etc/wpa_supplicant.conf
        test ! -e root/.ssh/authorized_keys
        test ! -e etc/dropbear/dropbear_ed25519_host_key
        help=$(./cmcc-sl1/bin/dropbearmulti dropbear -h 2>&1 || true)
        test -n "$help"
        ! printf '%s\n' "$help" | $bb grep -qi 'password login'
        ./cmcc-sl1/bin/dropbearmulti dropbear -V
        ;;
esac
cd /
$bb umount /mnt
echo CMCC_SL1_USRDATA_VERIFIED
$bb poweroff -f
INIT
printf '%s\n' "$mode" > "$tmp/mode"
chmod 755 "$tmp/init"
docker run --rm --platform linux/arm64 --network none -v "$tmp:/out" cmcc-sl1-ubi:3.22 sh -ec '
    mkdir /stage && cd /stage
    mkdir bin lib dev proc sys mnt sbin
    cp /bin/busybox bin/
    cp /lib/ld-musl-aarch64.so.1 lib/
    ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
    cp /usr/sbin/ubiattach /usr/sbin/ubiformat sbin/
    cp /out/init /out/mode .
    mknod dev/console c 5 1
    find . | cpio -o -H newc | gzip -1 > /out/init.cpio.gz'
python3 - "$kernel" "$tmp/init.cpio.gz" "$image" <<'PY'
import subprocess
import sys
from pathlib import Path

kernel, initrd, image = sys.argv[1:]
# A read-only file descriptor also supports paths containing commas in QEMU's drive syntax.
with Path(image).open("rb") as source:
    cmd = ["qemu-system-aarch64", "-M", "virt", "-cpu", "cortex-a53", "-m", "512M",
           "-nographic", "-monitor", "none", "-nic", "none", "-no-reboot",
           "-kernel", kernel, "-initrd", initrd,
           "-append", "console=ttyAMA0 rdinit=/init panic=-1 nandsim.parts=153 "
                      "nandsim.id_bytes=0xec,0xf1,0x00,0x95,0x40",
           "-drive", f"if=none,file=/dev/fd/{source.fileno()},format=raw,readonly=on,id=input",
           "-device", "virtio-blk-device,drive=input"]
    proc = subprocess.run(cmd, pass_fds=(source.fileno(),), stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=90)
log = proc.stdout.decode(errors="replace")
print(log)
if proc.returncode or "CMCC_SL1_USRDATA_VERIFIED" not in log.splitlines():
    sys.exit("Simulated NAND verification failed")
PY

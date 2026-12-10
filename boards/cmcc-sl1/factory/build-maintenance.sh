#!/bin/sh
# Build a fresh installer from the selected release kernel, DTB and BusyBox.
set -eu
out=$1
stage=$2
board=$(cd "$(dirname "$0")/.." && pwd)
cd "$stage"
dumpimage -T flat_dt -p 0 -o Image.gz "$out/firmware/BOOTIMG2.itb" >/dev/null
dumpimage -T flat_dt -p 1 -o cmcc-sl1.dtb "$out/firmware/BOOTIMG2.itb" >/dev/null
dt=cmcc-sl1.dtb
parts=/soc/nand-controller@11001000/nand@0/partitions
fdtput -t s "$dt" /chosen bootargs 'console=ttynull rdinit=/init sl1.maintenance=1 clk_ignore_unused pd_ignore_unused'
fdtput -r "$dt" "$parts/partition@e60000"
fdtput -c "$dt" "$parts/partition@e40000"
fdtput -t s "$dt" "$parts/partition@e40000" label MISC
fdtput -t x "$dt" "$parts/partition@e40000" reg e40000 80000
fdtput "$dt" "$parts/partition@e40000" read-only
for offset in c0000 800000 3ec0000; do
    fdtput -d "$dt" "$parts/partition@$offset" read-only
done
docker run --rm --network none --platform linux/arm64 -v "$stage:/out" -v "$board:/board:ro" \
    -v "$out/rootfs/rootfs.squashfs:/rootfs:ro" -v "$out/tools/sl1-flash-tools-arm64.tar.gz:/tools:ro" \
    cmcc-speaker-sl1-ubi:local sh -ec '
    unsquashfs -no-progress -d /stage /rootfs bin/busybox lib/ld-linux-aarch64.so.1 lib/libc.so.6 lib/libm.so.6 lib/libresolv.so.2 >/dev/null
    cd /stage && mkdir -p bin sbin dev sys proc tmp run
    tar -xzf /tools -C /tmp && (cd /tmp/sl1-flash-tools && sha256sum -c SHA256SUMS >/dev/null)
    for f in nandwrite ubidetach ubiattach ubiformat flash_erase; do cp "/tmp/sl1-flash-tools/$f" sbin/; done
    cp /board/factory/init . && cp /board/firmware/usb-network . && cp /out/install.sh .
    chmod 0755 init usb-network && chmod 0755 bin/busybox
    mknod dev/console c 5 1
    find . | cpio -o -H newc > /out/ramdisk.cpio'
python3 - "$board/firmware/nand/bootimg2.its" <<'PY'
from pathlib import Path
import sys
source = Path(sys.argv[1]).read_text().replace('fdt-1 {', '''
        ramdisk-1 { data = /incbin/("ramdisk.cpio"); type = "ramdisk"; arch = "arm64"; os = "linux"; compression = "none"; hash-1 { algo = "sha256"; }; };
        fdt-1 {''').replace('fdt = "fdt-1";', 'fdt = "fdt-1"; ramdisk = "ramdisk-1";')
Path("service.its").write_text(source.replace("Linux 7.3.0-cmcc-sl1-custom1 with BusyBox RAM root","CMCC-SL1 first install maintenance"))
PY
mkimage -f service.its maintenance.itb >/dev/null
test "$(wc -c <maintenance.itb)" -le 16777216

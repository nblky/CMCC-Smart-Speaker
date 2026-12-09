#!/bin/sh
set -eu
out=$(cd "$1" && pwd)
board=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d "$out/.firmware.XXXXXX")
trap 'rm -rf "$work"' EXIT
cp "$out/kernel/Image.gz" "$work/"
cp "$out/kernel/mt8516-cmcc-sl1.dtb" "$work/cmcc-sl1.dtb"
cd "$work"
sed -e 's/Linux RAM image for U-Boot/Buildroot NAND firmware/' \
    -e 's/Linux 7.3.0-cmcc-sl1-custom1 with BusyBox RAM root/Linux for CMCC SL1/' "$board/firmware/nand/bootimg2.its" > boot.its
mkimage -f boot.its BOOTIMG2.itb
test "$(wc -c < BOOTIMG2.itb)" -le 6029312
cat > root.ini <<'INI'
[root]
mode=ubi
image=/rootfs.squashfs
vol_id=0
vol_type=static
vol_name=rootfs
INI
# Reserve 24 of the 360 physical eraseblocks for UBI metadata and bad blocks.
test "$(wc -c < "$out/rootfs/rootfs.squashfs")" -le "$((336*126976))"
docker run --rm --network none --platform linux/arm64 -v "$work:/stage" -w /stage \
    -v "$out/rootfs/rootfs.squashfs:/rootfs.squashfs:ro" "$2" \
    ubinize -p 131072 -m 2048 -s 2048 -O 2048 -o ROOTFS2.ubi root.ini
test "$(wc -c < ROOTFS2.ubi)" -le 47185920
for input in '0 Image.gz' '1 cmcc-sl1.dtb'; do
    set -- $input
    dumpimage -T flat_dt -p "$1" -o extracted BOOTIMG2.itb
    cmp extracted "$2"
    rm extracted
done
shasum -a 256 BOOTIMG2.itb ROOTFS2.ubi > SHA256SUMS
mkdir -p "$out/firmware"
mv BOOTIMG2.itb ROOTFS2.ubi SHA256SUMS "$out/firmware/"

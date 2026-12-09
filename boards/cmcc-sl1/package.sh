#!/bin/sh
set -eu
board=$(CDPATH='' cd "$(dirname "$0")" && pwd)
check_only=no
if [ "${1:-}" = "--check-inputs" ]; then
    shift
    check_only=yes
fi
if [ ! -f "${1:-}" ] || [ ! -f "${2:-}" ]; then
    echo 'Set SL1_BOOT_FIT and SL1_ROOTFS_UBI to the SL1 baseline files listed in boards/cmcc-sl1/README.md.' >&2
    exit 2
fi
check_input() {
    expected=$(awk -v name="$2" '$2 == name {print $1}' "$board/baseline.SHA256SUMS")
    actual=$(shasum -a 256 < "$1")
    if [ "${actual%% *}" != "$expected" ]; then
        printf 'Unexpected SL1 baseline digest for %s\n' "$1" >&2
        exit 2
    fi
}
check_input "$1" BOOTIMG2.itb
check_input "$2" ROOTFS2.ubi
[ "$check_only" = no ] || exit 0

boot=$1
ubi=$2
out=$(CDPATH='' cd "$3" && pwd)
test -x "$out/buildroot/sl1-web"
work=$(mktemp -d "$out/.package.XXXXXX")
trap 'rm -rf "$work"' EXIT

# Read the previous release directly from UBI, then repack with the shared Web app.
"${UBI_EXTRACT:-ubireader_extract_files}" -p 131072 -o "$work/volumes" "$ubi"
volume=aud8516p1v2-consys-slc-128-rootfs
set -- "$work"/volumes/*/"$volume"
test "$#" = 1 && test -f "$1/sl1-services.squashfs"
mv "$1" "$work/root"

docker run --rm --platform linux/arm64 --network none \
    -v "$work:/stage" -v "$out/buildroot/sl1-web:/inputs/sl1-web:ro" \
    -v "$board/firmware/webui:/inputs/webui:ro" \
    "${SL1_UBI_IMAGE:-cmcc-speaker-sl1-ubi:local}" sh -ec '
    cd /stage
    unsquashfs -no-progress -d services root/sl1-services.squashfs >/dev/null
    rm -rf services/run/sl1-web services/run/sl1-wpa.conf services/var/lib/bluetooth
    rm -f services/var/lib/dbus/machine-id services/etc/sl1/wpa.conf services/etc/sl1/bluetooth-name
    mkdir -p services/var/lib/bluetooth
    install -m 755 /inputs/sl1-web /inputs/webui/start /inputs/webui/provision-ap \
        /inputs/webui/dhcp /inputs/webui/dhcp-client /inputs/webui/network-time services/opt/sl1-web/
    mksquashfs services next.squashfs -no-progress -all-root -no-xattrs -comp xz -b 1M >/dev/null
    mv next.squashfs root/sl1-services.squashfs

    cd root/sl1-wake-test
    find . -type d -exec chmod 755 {} +
    find . -type f -exec chmod 644 {} +
    chmod 755 start acoustics play-pause voice-input bin/* lib/ld-linux-aarch64.so.1 wake/sl1-kws
    sha256sum -c .manifest.sha256 >/dev/null
    cd /stage

    cat > /tmp/ubinize.ini <<EOF
[rootfs]
mode=ubi
image=/tmp/root.ubifs
vol_id=0
vol_type=dynamic
vol_name=aud8516p1v2-consys-slc-128-rootfs
vol_size=42663936
vol_alignment=1
EOF
    mkfs.ubifs -r root -U -m 2048 -e 126976 -c 336 -x lzo -F -o /tmp/root.ubifs
    ubinize -o ROOTFS2.ubi -m 2048 -p 131072 -s 2048 -O 2048 /tmp/ubinize.ini
    test "$(wc -c < ROOTFS2.ubi)" -le 47185920
    '

"${UBI_EXTRACT:-ubireader_extract_files}" -p 131072 -o "$work/readback" "$work/ROOTFS2.ubi"
set -- "$work"/readback/*/"$volume"/sl1-services.squashfs
test "$#" = 1
cmp "$work/root/sl1-services.squashfs" "$1"
unsquashfs -cat "$1" opt/sl1-web/sl1-web > "$work/sl1-web"
cmp "$out/buildroot/sl1-web" "$work/sl1-web"

# The NAND boot FIT and its runtime module ABI are the pinned SL1 baseline.
cp "$boot" "$work/BOOTIMG2.itb"
boot_size=$(wc -c < "$work/BOOTIMG2.itb")
test "$(( (boot_size + 2047) / 2048 * 2048 ))" -le 6029312
(cd "$work" && shasum -a 256 BOOTIMG2.itb ROOTFS2.ubi > SHA256SUMS)
mv "$work/BOOTIMG2.itb" "$work/ROOTFS2.ubi" "$work/SHA256SUMS" "$out/"

#!/bin/sh
# Generated release constants are prepended by the package builder.
set -eu
export PATH=/test-tools:/usr/sbin:/usr/bin:/sbin:/bin
umask 077
fail() { echo "SL1 first install: $*" >&2; exit 1; }
hash() { sha256sum "$1" | cut -d' ' -f1; }
matches() { test "$(hash "$1")" = "$2" || fail "digest mismatch: $1"; }
part() {
    for p in /sys/class/mtd/mtd*/name; do
        [ "$(cat "$p")" = "$1" ] || continue
        dir=${p%/name}
        [ "$(cat "$dir/offset")" = "$2" ] && [ "$(cat "$dir/size")" = "$3" ] &&
        [ "$(cat "$dir/erasesize")" = 131072 ] && [ "$(cat "$dir/writesize")" = 2048 ] &&
        [ "$(cat "$dir/ecc_failures")" = 0 ] || fail "geometry or ECC: $1"
        if [ "$4" = rw ]; then
            [ "$(( $(cat "$dir/flags") & 1024 ))" = 1024 ] &&
            [ "$(cat "$dir/bad_blocks")" = 0 ] || fail "target write protection or bad block: $1"
        fi
        echo "/dev/${dir##*/}"
        return
    done
    fail "missing partition $1"
}
get_image() {
    wget -q -T 45 -O "$1" "$url/$1"
    matches "$1" "$2"
}
notify() { wget -q -T 15 -O /dev/null --post-data "$1" "$url/event/$identity"; }
write_raw() {
    flash_erase "$1" 0 0
    nandwrite -q -p "$1" "$2"
    sync
    matches "${1}ro" "$3"
}
[ "$(id -u)" = 0 ] || fail "requires maintenance Linux"
grep -qw 'sl1.maintenance=1' /proc/cmdline || fail "requires RAM maintenance boot"
awk '$2 == "/" && ($3 == "rootfs" || $3 == "ramfs" || $3 == "tmpfs") {ok=1} END {exit !ok}' /proc/mounts ||
    fail "root is not in RAM"
[ "$(tr -d '\000' </sys/firmware/devicetree/base/model)" = "CMCC SL1" ] || fail "wrong board"
for u in /sys/class/ubi/ubi*/mtd_num; do [ ! -e "$u" ] || fail "NAND already attached"; done
url=http://192.168.77.2:18873
work=/tmp/sl1-first-install
mkdir "$work" || fail "another installation has started in this RAM session"
cd "$work"
ub=$(part UBOOT 786432 524288 rw)
bi=$(part BOOTIMG2 8388608 6029312 rw)
rt=$(part ROOTFS2 65798144 47185920 rw)
misc=$(part MISC 14942208 524288 ro)
nv=$(part NVRAM 1310720 1048576 ro)
a_boot=$(part BOOTIMG1 2359296 6029312 ro)
a_root=$(part ROOTFS1 18612224 47185920 ro)
matches "${a_boot}ro" "$stock_boot"
matches "${a_root}ro" "$stock_root"
matches "${misc}ro" "$stock_misc"
matches "${ub}ro" "$stock_lk"
identity=$(hash "${nv}ro")
# The host records an erase-state B and the original LK before acknowledging a write.
resume=$(wget -q -T 15 -O - "$url/state/$identity")
if [ "$resume" != resume ]; then
    [ "$resume" = new ] || fail "unknown host session"
    matches "${bi}ro" "$blank_boot"
    matches "${rt}ro" "$blank_root"
fi
dd if="${ub}ro" of=original-lk.bin bs=131072 count=4
matches original-lk.bin "$stock_lk"
wget -q -T 20 -O /dev/null --post-file original-lk.bin "$url/backup/$identity"
get_image ROOTFS2.ubi "$root_hash"
ubiformat "$rt" -q -y -O 2048 -f ROOTFS2.ubi
rm ROOTFS2.ubi
ubiattach /dev/ubi_ctrl -d 0 -m "${rt#/dev/mtd}" -O 2048
[ "$(cat /sys/class/ubi/ubi0_0/type)" = static ]
[ "$(cat /sys/class/ubi/ubi0_0/name)" = rootfs ]
matches /dev/ubi0_0 "$squash_hash"
ubidetach /dev/ubi_ctrl -m "${rt#/dev/mtd}"
notify ROOTFS2_OK
get_image BOOTIMG2.itb "$boot_hash"
write_raw "$bi" BOOTIMG2.itb "$padded_boot"
notify BOOTIMG2_OK
get_image UBOOT-cold.gfh "$loader_hash"
# Recheck the original loader immediately before the sole bootloader write.
matches "${ub}ro" "$stock_lk"
write_raw "$ub" UBOOT-cold.gfh "$padded_loader"
sync
notify UBOOT_OK
echo "SL1_FIRST_INSTALL_READBACK_OK"

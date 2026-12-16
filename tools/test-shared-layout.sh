#!/bin/sh
# Host-only checks: run the production naming script against board fixtures.
set -eu
cd "$(dirname "$0")/.."
common=boards/common/rootfs-overlay
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
sed -e 's|^\. /etc/default/cmcc-web$|. ./board|' \
    -e 's|/sys/class/net/wlan0/address|./wlan0|' \
    -e 's|/run/sl1-radio-nvram/WIFI|./nvram|g' \
    "$common/opt/cmcc-web/default-receiver-name" > "$tmp/name"

check_names() (
    cp "boards/$1/rootfs-overlay/etc/default/cmcc-web" "$tmp/board"
    cd "$tmp"
    printf '%s\n' '02:11:22:33:96:57' > wlan0
    test "$(sh name)" = "$2-Speaker-9657"
    test "$(sh name airplay)" = "$2-AirPlay-9657"
    test "$(sh name dlna)" = "$2-DLNA-9657"
    test "$(sh name --mac)" = '02:11:22:33:96:57'
    printf '%s\n' '00:00:00:00:00:00' > wlan0
    test "$(sh name)" = "$2-Speaker"
    if sh name --mac; then exit 1; fi
    if [ "$1" = cmcc-sl1 ]; then
        rm wlan0
        printf '\000\000\000\000\002\021\042\063\252\274' > nvram
        test "$(sh name airplay)" = SL1-AirPlay-AABC
    fi
)
check_names cmcc-s1 S1
check_names mini-s1 MINI-S1I
check_names cmcc-sl1 SL1

for dir in "$common" boards/common/rtl8723ds-overlay package/cmcc-web package/cmcc-airplay package/cmcc-dlna app/webui; do
    if grep -ErnI '(/run|/opt)/(sl1|s1|cmcc-s1)-(config|web|settings-ready|dlna|media-volume|receiver-settings|cast-focus|music|bt/|ring-started)|/org/cmcc/(sl1|s1|mini[-_]s1i?)/|X-SL1-Request|Souds-' "$dir"; then
        echo "Board-specific shared paths in $dir" >&2
        exit 1
    fi
done
for board in cmcc-s1 cmcc-sl1 mini-s1; do
    sh tools/defconfig.sh "$board" > "$tmp/config"
    grep -Eq "^BR2_PACKAGE_BUSYBOX_CONFIG_FRAGMENT_FILES=\".*/boards/common/busybox.fragment .*/boards/$board/busybox.fragment\"$" "$tmp/config"
    for pkg in CMCC_WEB CMCC_DLNA CMCC_AIRPLAY; do
        grep -qx "BR2_PACKAGE_$pkg=y" "$tmp/config"
    done
done
grep -qx 'CONFIG_BB_SYSCTL=y' boards/common/busybox.fragment
# A leftover link in a reused Buildroot target must not satisfy the applet check.
mkdir -p "$tmp/target/etc/default" "$tmp/target/sbin" "$tmp/build/busybox-1"
cp boards/cmcc-sl1/rootfs-overlay/etc/default/cmcc-web "$tmp/target/etc/default/"
ln -s /bin/sh "$tmp/target/sbin/sysctl"
sed '/^CONFIG_BB_SYSCTL=/d' boards/common/busybox.fragment > "$tmp/build/busybox-1/.config"
if BUILD_DIR="$tmp/build" BR2_EXTERNAL_CMCC_SPEAKER_PATH="$PWD" FIRMWARE_VERSION=test \
    sh boards/common/install-release.sh "$tmp/target" 2>"$tmp/rejection"; then
    echo 'Accepted BusyBox without sysctl' >&2
    exit 1
fi
grep -qx 'Missing BusyBox option: CONFIG_BB_SYSCTL=y' "$tmp/rejection"
grep -Eq '^[[:space:]]*select BR2_PACKAGE_CMCC_NQPTP$' package/cmcc-airplay/Config.in
grep -Eq '^[[:space:]]*select BR2_PACKAGE_LIBUPNP$' package/cmcc-dlna/Config.in
echo 'Shared names, paths and board configs: OK'

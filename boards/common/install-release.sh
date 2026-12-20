#!/bin/sh
set -eu
root=$1
# Old Buildroot volumes keep deleted overlay files. Clean only generated paths.
test -n "$root" && test "$root" != /
rm -rf "$root/opt/sl1-web" "$root/opt/sl1-dlna"
rm -f "$root/etc/sl1/persist-settings" "$root/etc/sl1/release"
version=${FIRMWARE_VERSION:?missing firmware version}
case "$version" in [!A-Za-z0-9]*|*[!A-Za-z0-9.+_-]*) echo 'Invalid firmware version' >&2; exit 1 ;; esac
[ "${#version}" -le 64 ] || exit 1
. "$root/etc/default/cmcc-web"
# A reused target can still contain links to applets missing from the new binary.
set -- "${BUILD_DIR:?}"/busybox-[0-9]*/.config
if [ "$#" -ne 1 ] || [ ! -f "$1" ]; then
    echo 'Expected one BusyBox build configuration; check the board build volume' >&2
    exit 1
fi
while IFS= read -r option; do
    case "$option" in CONFIG_*=*) ;; *) continue ;; esac
    grep -Fqx "$option" "$1" || { echo "Missing BusyBox option: $option" >&2; exit 1; }
done < "$BR2_EXTERNAL_CMCC_SPEAKER_PATH/boards/common/busybox.fragment"
for path in sbin/sysctl usr/bin/flock usr/bin/timeout usr/sbin/ntpd usr/sbin/udhcpd \
    usr/bin/cmcc-web usr/bin/bluealsa usr/bin/bluealsa-aplay usr/bin/nqptp \
    usr/bin/shairport-sync usr/bin/gmediarender usr/sbin/cmcc-diagnostics \
    opt/cmcc-airplay/service opt/cmcc-dlna/service opt/cmcc-web/default-receiver-name \
    opt/cmcc-web/dhcp-client etc/init.d/S99cmcc-diagnostics; do
    test -x "$root/$path" || { echo "Missing speaker component: $path" >&2; exit 1; }
done
grep -qx 'Class = 0x000414' "$root/etc/bluetooth/main.conf"
case "$CMCC_MODEL" in
    CMCC-S1|CMCC-SL1) voice=linux-voice-assistant-cpp ;;
    'CMCC-MINI S1I') voice=mini-s1-array ;;
    *) echo 'Unknown speaker model' >&2; exit 1 ;;
esac
test -x "$root/usr/bin/$voice" || { echo "Missing speaker component: $voice" >&2; exit 1; }
rm -f "$root/etc/cmcc-s1-upgrade.pub" "$root/etc/cmcc-sl1-upgrade.pub" "$root/etc/cmcc-mini-s1-upgrade.pub"
test -x "$root/usr/sbin/cmcc-prepare-settings"
# Only the provisioning service may start dnsmasq.
rm -f "$root/etc/init.d/S80dnsmasq"
printf '%s\n' "$version" > "$root/etc/cmcc-release"
printf '%s\n' "$PROFILE" > "$root/etc/cmcc-profile"
printf 'CMCC Speaker OS %s (%s)\n' "$version" "$CMCC_MODEL" > "$root/etc/issue"
# Buildroot links /etc/os-release to this file before the post-build hooks.
cat > "$root/usr/lib/os-release" <<EOF
NAME="CMCC Speaker OS"
ID=cmcc-speaker
ID_LIKE=buildroot
VERSION_ID="$version"
VERSION="$version"
PRETTY_NAME="CMCC Speaker OS $version ($PROFILE)"
CMCC_PROFILE="$PROFILE"
VARIANT="$CMCC_MODEL"
BUILDROOT_VERSION="$CMCC_BUILDROOT_VERSION"
EOF
if [ "${CMCC_SPEAKER_OS:-0}" = 1 ]; then
    sh "$BR2_EXTERNAL_CMCC_SPEAKER_PATH/boards/cmcc-s1/speaker-os/install.sh" "$root"
fi

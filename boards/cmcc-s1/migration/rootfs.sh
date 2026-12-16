#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Run under Buildroot's fakeroot. Do not install migration files in target/.
set -eu
images=/build/cmcc-s1/images
host=/build/cmcc-s1/host
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
printf '%s  %s\n' "$BASE_SHA256" "$images/rootfs.ubifs" | sha256sum -c -
tar --numeric-owner -xf "$images/rootfs.tar" -C "$root"
grep -Fxq 'export CMCC_MODEL=CMCC-S1' "$root/etc/default/cmcc-web"
test "$(cat "$root/etc/cmcc-release")" = "$BASE_VERSION"
test "$(cat "$root/etc/cmcc-profile")" = "$PROFILE"
for name in flash_erase nanddump nandwrite; do test -x "$root/usr/sbin/$name"; done
test ! -e "$root/etc/cmcc-s1-upgrade.pub"
install -m 755 /stage/cmcc-web "$root/usr/bin/cmcc-web"
install -m 755 /stage/cmcc-s1-migrate "$root/usr/sbin/cmcc-s1-migrate"
install -Dm 444 /stage/recovery.img "$root/usr/share/cmcc-s1/migration/recovery.img"
printf '%s\n' "$MIGRATION_VERSION" > "$root/etc/cmcc-release"
printf 'CMCC Speaker OS %s (CMCC-S1)\n' "$MIGRATION_VERSION" > "$root/etc/issue"
sed -i "s/$BASE_VERSION/$MIGRATION_VERSION/g" "$root/usr/lib/os-release"
"$host/sbin/mkfs.ubifs" -d "$root" -e 0x1f000 -c 740 -m 0x800 -x lzo -o /stage/system.ubifs

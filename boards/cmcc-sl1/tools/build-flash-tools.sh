#!/bin/sh
# Build portable ARM64 mtd-utils for the SL1 maintenance Linux.
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
tar -xf /mtd-utils.tar.bz2 --strip-components=1
./configure --without-jffs --without-ubifs --without-tests --without-zstd \
    --without-lzo --without-zlib --without-xattr --without-crypto --disable-ubihealthd
programs='flash_erase nanddump nandwrite ubiformat ubiattach ubidetach ubiblock ubinfo'
make -j"${JOBS:-8}" LDFLAGS=-static $programs
mkdir sl1-flash-tools
for program in $programs; do
    if readelf -l "$program" | grep -q INTERP; then
        echo "$program requires an external runtime" >&2
        exit 1
    fi
    install -s "$program" sl1-flash-tools/
    "sl1-flash-tools/$program" --version
done
cp COPYING sl1-flash-tools/
(cd sl1-flash-tools && sha256sum $programs COPYING > SHA256SUMS)
tar --sort=name --mtime=@0 --owner=0 --group=0 -czf tools.tar.gz sl1-flash-tools
install -m 644 tools.tar.gz /out/sl1-flash-tools-arm64.tar.gz.tmp
mv /out/sl1-flash-tools-arm64.tar.gz.tmp /out/sl1-flash-tools-arm64.tar.gz

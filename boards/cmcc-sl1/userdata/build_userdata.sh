#!/bin/sh
# Run on AArch64 Linux. All inputs are read from the directory named in $1.
set -eu
if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
    echo "Usage: build_userdata.sh INPUT_DIR OUTPUT_DIR [devtools|stock-services]" >&2
    exit 2
fi
profile=${3:-devtools}
case "$profile" in
    devtools) image_name=CMCC_SL1-USRDATA-devtools.ubi ;;
    stock-services) image_name=CMCC_SL1-USRDATA-stock-services.ubi ;;
    *) echo "Unknown profile: $profile" >&2; exit 2 ;;
esac
source_dir=$(cd "$(dirname "$0")" && pwd)
inputs=$(cd "$1" && pwd)
mkdir -p "$2"
out=$(cd "$2" && pwd)
test "$(uname -m)" = aarch64
archive=dropbear-2024.86.tar.bz2
(cd "$inputs" && sha256sum -c -) <<'SUMS'
e78936dffc395f2e0db099321d6be659190966b99712b55c530dd0a1822e0a5e  dropbear-2024.86.tar.bz2
SUMS
if [ "$profile" = devtools ]; then
    (cd "$inputs" && sha256sum -c -) <<'SUMS'
441953420d4ebba5d4e21b47fdb4dfbb9522db3dbcdb4b40b9b811c46322e5ab  adbd
SUMS
fi
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -xjf "$inputs/$archive" -C "$work"
cd "$work/dropbear-2024.86"
# Use SSH public keys in a development system that chooses to run the server.
echo '#define DROPBEAR_SVR_PASSWORD_AUTH 0' > localoptions.h
./configure --disable-zlib --enable-static > "$work/configure.log"
make -j"$(getconf _NPROCESSORS_ONLN)" PROGRAMS="dropbear dropbearkey" MULTI=1 STATIC=1 > "$work/make.log"
strip dropbearmulti
readelf -h dropbearmulti | grep -Eq 'Machine: +AArch64'
if readelf -lW dropbearmulti | grep -q INTERP; then
    echo 'Expected a statically linked Dropbear executable' >&2
    exit 1
fi
./dropbearmulti dropbear -V

stage=$work/stage
install -d -m 755 "$stage/etc" "$stage/cmcc-sl1/bin"
install -m 755 dropbearmulti "$stage/cmcc-sl1/bin/"
install -m 644 LICENSE "$stage/cmcc-sl1/dropbear-LICENSE"
if [ "$profile" = devtools ]; then
    install -m 755 "$inputs/adbd" "$stage/cmcc-sl1/bin/"
    echo 'CMCC_SL1-20190420022455-devtools-1' > "$stage/etc/baseline-version"
    (cd "$stage" && sha256sum etc/baseline-version cmcc-sl1/bin/adbd cmcc-sl1/bin/dropbearmulti cmcc-sl1/dropbear-LICENSE > cmcc-sl1/SHA256SUMS)
else
    install -d -m 755 "$stage/cmcc-sl1/systemd" "$stage/dingdong/etc" "$stage/misc/adb" "$stage/var" "$stage/tmp" "$stage/config"
    install -d -m 700 "$stage/root" "$stage/root/.ssh" "$stage/etc/dropbear"
    printf '1\n' > "$stage/dingdong/etc/log.txt"
    echo 'CMCC_SL1-20190830124003-stock-services-2' > "$stage/etc/baseline-version"
    install -m 755 "$source_dir/stock-service.sh" "$stage/cmcc-sl1/bin/stock-service"
    install -m 755 "$source_dir/boot.sh" "$stage/boot.sh"
    install -d -m 755 "$stage/autostart.d"
    install -m 644 "$source_dir"/cmcc-sl1-*.service "$stage/cmcc-sl1/systemd/"
    (cd "$stage" && sha256sum boot.sh etc/baseline-version dingdong/etc/log.txt \
      cmcc-sl1/bin/* cmcc-sl1/systemd/* cmcc-sl1/dropbear-LICENSE > cmcc-sl1/SHA256SUMS)
fi
mkfs.ubifs -r "$stage" -U -m 2048 -e 126976 -c 129 -F -o "$work/volume.ubifs"
cat > "$work/ubinize.cfg" <<CFG
[useradata]
mode=ubi
image=$work/volume.ubifs
vol_id=0
vol_size=16379904
vol_type=dynamic
vol_name=useradata
CFG
ubinize -o "$work/devtools.ubi" -m 2048 -p 131072 -s 2048 -O 2048 "$work/ubinize.cfg"
test "$(wc -c < "$work/devtools.ubi")" -le 20054016
# Publish the image only when generation succeeds.
candidate=$(mktemp "$out/.userdata.XXXXXX")
trap 'rm -rf "$work"; rm -f "$candidate"' EXIT
cp "$work/devtools.ubi" "$candidate"
chmod 644 "$candidate"
mv -f "$candidate" "$out/$image_name"
(cd "$out" && sha256sum "$image_name")

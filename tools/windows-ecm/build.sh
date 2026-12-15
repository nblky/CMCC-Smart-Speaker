#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
cd "$(dirname "$0")"
root=$(cd ../.. && pwd)
output="$root/out/windows-ecm"
cache="$root/.cache/dl/wintun-0.14.1.zip"
sha=07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51
mkdir -p "$output" "$root/.cache/dl"
work=$(mktemp -d "$output/stage.XXXXXX")
trap 'rm -rf "$work"' EXIT
if [ ! -f "$cache" ]; then
    curl -fLsS --retry 2 https://www.wintun.net/builds/wintun-0.14.1.zip -o "$work/wintun.zip"
    printf '%s  %s\n' "$sha" "$work/wintun.zip" | shasum -a 256 -c
    mv "$work/wintun.zip" "$cache"
fi
printf '%s  %s\n' "$sha" "$cache" | shasum -a 256 -c
go test -mod=readonly ./...
go mod verify
pkg="$work/CMCC-ECM"
mkdir -p "$pkg/licenses"
unzip -p "$cache" wintun/LICENSE.txt > "$pkg/licenses/Wintun.txt"
for mod in golang.org/x/sys golang.zx2c4.com/wintun; do
    dir=$(go list -m -f '{{.Dir}}' "$mod")
    cp "$dir/LICENSE" "$pkg/licenses/${mod##*/}-go.txt"
done
goroot=$(go env GOROOT)
if [ ! -f "$goroot/LICENSE" ]; then
    goroot=$(dirname "$goroot")
fi
cp "$goroot/LICENSE" "$pkg/licenses/Go.txt"
cp README.md "$pkg/"
awk '{printf "%s\r\n", $0}' Start.cmd > "$pkg/Start.cmd"
export GOOS=windows CGO_ENABLED=0
for arch in amd64 arm64; do
    export GOARCH="$arch"
    mkdir "$pkg/$arch"
    go vet ./...
    go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$pkg/$arch/cmcc-ecm.exe" .
    unzip -p "$cache" "wintun/bin/$arch/wintun.dll" > "$pkg/$arch/wintun.dll"
done
cd "$work"
zip -qr CMCC-Windows-ECM.zip CMCC-ECM
unzip -tq CMCC-Windows-ECM.zip
mv CMCC-Windows-ECM.zip "$output/"
shasum -a 256 "$output/CMCC-Windows-ECM.zip"

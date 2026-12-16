#!/bin/sh
set -eu
root=$(cd "${1:?supply the unpacked CMCC-MINI S1I factory system directory}" && pwd)
board=$(cd "$(dirname "$0")" && pwd)
target="$board/../../../.cache/mini-s1-wake"
mkdir -p "$target"
(cd "$root" && shasum -a 256 -c "$board/assets.sha256") >/dev/null
while read -r digest path; do
    mkdir -p "$target/$(dirname "$path")"
    cp -L "$root/$path" "$target/$path"
done < "$board/assets.sha256"
(cd "$target" && shasum -a 256 -c "$board/assets.sha256")

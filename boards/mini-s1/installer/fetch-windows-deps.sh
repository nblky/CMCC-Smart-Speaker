#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
lock="$(dirname "$0")/windows-sources.lock"
mkdir -p "$1"
out=$(cd "$1" && pwd)
while read -r sha name url; do
    if [ ! -f "$out/$name" ]; then
        tmp=$(mktemp "$out/$name.XXXXXX")
        trap 'rm -f "$tmp"' EXIT
        curl -fLsS --retry 2 -o "$tmp" "$url"
        printf '%s  %s\n' "$sha" "$tmp" | shasum -a 256 -c
        mv "$tmp" "$out/$name"
        trap - EXIT
    else
        printf '%s  %s\n' "$sha" "$out/$name" | shasum -a 256 -c
    fi
done < "$lock"

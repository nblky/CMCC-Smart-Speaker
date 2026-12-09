#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p .cache/sources
while read -r hash name url; do
    if [ "$#" -gt 0 ]; then
        matched=no
        for prefix in "$@"; do
            case "$name" in "$prefix"-*) matched=yes ;; esac
        done
        [ "$matched" = yes ] || continue
    fi
    file=".cache/sources/$name"
    if [ ! -f "$file" ]; then
        temporary=$(mktemp ".cache/sources/$name.XXXXXX")
        trap 'rm -f "$temporary"' EXIT
        curl -fL --retry 2 -o "$temporary" "$url"
        printf '%s  %s\n' "$hash" "$temporary" | shasum -a 256 -c -
        mv "$temporary" "$file"
        trap - EXIT
    fi
    printf '%s  %s\n' "$hash" "$file" | shasum -a 256 -c -
done < "${SOURCES_LOCK:-tools/sources.lock}"

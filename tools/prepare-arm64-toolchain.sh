#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
set -eu
if [ ! -x /build/toolchain/bin/aarch64-none-linux-gnu-gcc ]; then
    archive=/project/.cache/sources/$(awk '$2 ~ /^arm-gnu-toolchain-/ {print $2}' /project/tools/sources.lock)
    unpack=$(mktemp -d /build/toolchain.XXXXXX)
    trap 'rm -rf "$unpack"' EXIT
    tar -xJf "$archive" --strip-components=1 -C "$unpack"
    mv "$unpack" /build/toolchain
    trap - EXIT
fi

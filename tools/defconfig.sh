#!/bin/sh
set -eu
cd "$(dirname "$0")/../configs"
case "$1" in
    cmcc-s1|cmcc-sl1) cat common.fragment arm64.fragment ;;
    cmcc-mini-s1i|mini-s1) set -- mini-s1; cat common.fragment ;;
    *) exit 2 ;;
esac
cat "$(printf %s "$1" | tr - _).fragment"
printf 'BR2_PACKAGE_BUSYBOX_CONFIG_FRAGMENT_FILES="$(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/boards/common/busybox.fragment $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/boards/%s/busybox.fragment"\n' "$1"

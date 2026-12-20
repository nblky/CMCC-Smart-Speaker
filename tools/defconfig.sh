#!/bin/sh
set -eu
cd "$(dirname "$0")/../configs"
case "$1" in
    cmcc-s1|cmcc-sl1)
        cat common.fragment
        if [ "${CMCC_SPEAKER_OS:-0}" = 1 ]; then
            test "$1" = cmcc-s1
            sed '/^BR2_PACKAGE_CMCC_FACTORY_WAKE=/d; /^BR2_STRIP_EXCLUDE_DIRS=/d' arm64.fragment
            echo 'BR2_PACKAGE_LINUX_VOICE_ASSISTANT_CPP_S1_SHERPA=y'
            echo 'BR2_PACKAGE_FDK_AAC=y'
            echo '# BR2_PACKAGE_LIBFREEAPTX is not set'
            echo '# BR2_PACKAGE_LIBOPENAPTX is not set'
        else
            cat arm64.fragment
        fi ;;
    cmcc-mini-s1i|mini-s1) set -- mini-s1; cat common.fragment ;;
    *) exit 2 ;;
esac
cat "$(printf %s "$1" | tr - _).fragment"
printf 'BR2_PACKAGE_BUSYBOX_CONFIG_FRAGMENT_FILES="$(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/boards/common/busybox.fragment $(BR2_EXTERNAL_CMCC_SPEAKER_PATH)/boards/%s/busybox.fragment"\n' "$1"

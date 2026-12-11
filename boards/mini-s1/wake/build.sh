#!/bin/sh
set -eu
root=/project/.cache/mini-s1-wake
board=/project/boards/mini-s1/wake
cd "$root"
sha256sum --check "$board/assets.sha256" >/dev/null
cc=mipsel-linux-gnu-gcc
# Link the helper against the matching factory glibc ABI.
"$cc" -std=c11 -O2 -Wall -Wextra -Werror -no-pie -nostdlib \
    "$("$cc" -print-file-name=crt1.o)" "$("$cc" -print-file-name=crti.o)" \
    "$board/listen.c" -Lusr/lib -Llib -Wl,-rpath-link,usr/lib:lib \
    -l:libvoice_trigger.so -Wl,--no-as-needed -l:libutils.so -l:libc.so.6 -lgcc \
    "$("$cc" -print-file-name=crtn.o)" -o /out/mini-s1-wake-listen

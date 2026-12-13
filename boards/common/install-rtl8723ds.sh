#!/bin/sh
# Run in the unpacked kernel tree. Both radio drivers are built in.
set -eu
common=/project/boards/common
patch -F0 -p1 < "$common/rtl8723ds-address.patch"
cp "$common/cmcc-radio.h" include/linux/
cp "$common/cmcc-radio.c" "$1/cmcc-factory.c" drivers/firmware/
printf '\nobj-$(CONFIG_RTW88_8723DS) += cmcc-radio.o cmcc-factory.o\n' >> drivers/firmware/Makefile

#!/bin/sh
export PATH=/bin

mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys

echo "CMCC-MINI S1I RAM diagnostic ready"
while :; do
	/bin/sh -i </dev/ttyGS0 >/dev/ttyGS0 2>&1
	sleep 1
done

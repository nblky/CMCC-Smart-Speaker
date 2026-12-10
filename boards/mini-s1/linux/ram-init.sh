#!/bin/sh
export PATH=/bin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys

echo "MINI-S1 RAM diagnostic ready"
while :; do
	if [ -c /dev/ttyGS0 ]; then
		# Wait for the host to open the CDC ACM port. getty relaunches
		# the diagnostic shell after the USB cable is reconnected.
		getty -n -l /bin/sh 115200 ttyGS0 vt100
	fi
	sleep 1
done

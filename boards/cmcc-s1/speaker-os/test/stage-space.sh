#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Read-only check for S1 firmware predating upgrade.stageFreeBytes. Run from
# the console or feed to an already authorized shell. No mounts or MTD I/O.
set -eu
export LC_ALL=C
fail_check() { echo "S1 stage check failed: $1" >&2; exit 2; }
case "$#:${1:-}" in
    1:*) cd / ;;
    3:--fixture) cd "$2"; shift 2; echo 'FIXTURE ONLY' ;;
    *) fail_check 'expected web package size in bytes' ;;
esac
# Accept decimal bytes only before asking the shell to do arithmetic.
case "$1" in ''|0*|*[!0-9]*) fail_check 'invalid package size' ;; esac
[ "${#1}" -le 9 ] && [ "$1" -le 112197632 ] || fail_check 'package larger than data partition'
minimum=$(($1 + 4194304))
[ -r sys/firmware/devicetree/base/compatible ] &&
    tr '\000' '\n' <sys/firmware/devicetree/base/compatible | grep -qx 'cmcc,cmcc-s1' || fail_check 'expected CMCC-S1'
awk '{for (i=1; i<=NF; i++) {
    if ($i ~ /^root=/) roots++
    if ($i == "root=ubi0:rootfs") nand++
    if ($i ~ /^rdinit=/) ram++
}} END {exit !(roots==1 && nand==1 && !ram)}' proc/cmdline || fail_check 'expected NAND boot'
[ -e run/cmcc-settings-ready ] || fail_check 'settings unavailable'
# S38 mounts the data volume by name. Do not accept a tmpfs fallback,
# duplicate mount, read-only filesystem or the size of some other volume.
mountpoint=/run/cmcc-s1-data
source=$(awk -v path="$mountpoint" '$2==path {
    count++; opts="," $4 ","
    if ($1 ~ /^ubi[0-9]+:data$/ && $3=="ubifs" && opts ~ /,rw,/ && opts !~ /,ro,/ && opts ~ /,noexec,/) good=$1
} END {if (count!=1 || !good) exit 1; print good}' proc/mounts) || fail_check 'expected one writable noexec UBIFS data mount'
ubi=${source%:data}
[ "$(cat "sys/class/ubi/${ubi}_0/name")" = data ] &&
    [ "$(cat "sys/class/ubi/$ubi/ro_mode")" = 0 ] || fail_check 'unexpected or read-only UBI volume'
mtd=$(cat "sys/class/ubi/$ubi/mtd_num") || fail_check 'unknown MTD device'
case "$mtd" in ''|*[!0-9]*) fail_check 'invalid MTD number' ;; esac
partition=sys/class/mtd/mtd$mtd
[ "$(cat "$partition/name")" = data ] && [ "$(cat "$partition/size")" = 112197632 ] &&
    [ "$(cat "$partition/offset")" = 156237824 ] || fail_check 'unexpected data partition'
# BusyBox df -P keeps the device and all numeric columns on one line.
# Reject an error even when df produced a partial but valid-looking line.
report=$(df -Pk "$mountpoint") || fail_check 'df failed'
free=$(printf '%s\n' "$report" | awk -v src="$source" -v path="$mountpoint" '
    NR==2 && NF==6 && $1==src && $6==path && $2 ~ /^[1-9][0-9]*$/ && $2<=109568 &&
        $4 ~ /^(0|[1-9][0-9]*)$/ && $4+0<=$2+0 { value=$4; valid=1 }
    END { if (NR!=2 || !valid) exit 1; print value }') || fail_check 'invalid data capacity'
available=$((free * 1024))
ready=false
if [ "$available" -ge "$minimum" ]; then ready=true; fi
printf 'CMCC-S1 boot=nand data=ubifs minimumStageBytes=%s actualStageFreeBytes=%s stageSpaceReady=%s\n' \
    "$minimum" "$available" "$ready"
[ "$ready" = true ]

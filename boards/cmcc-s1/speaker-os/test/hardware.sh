#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Run once through the S1 console. No writes, playback, capture or network I/O.
set -eu
export LC_ALL=C
case "$#:${1:-}" in
    0:) cd / ;;
    2:--fixture) cd "$2"; echo 'FIXTURE ONLY' ;;
    *) echo 'usage: sh hardware.sh' >&2; exit 2 ;;
esac
failures=0
missing() {
    echo "CHECK $1"
    failures=$((failures + 1))
}
[ -r sys/firmware/devicetree/base/compatible ] &&
    tr '\000' '\n' <sys/firmware/devicetree/base/compatible | grep -qx 'cmcc,cmcc-s1' || {
        echo 'Expected a CMCC-S1 device tree' >&2; exit 2
    }
kernel=$(cat proc/sys/kernel/osrelease)
if ! printf '%s\n' "$kernel" | grep -Eq '^7\.3\.[0-9]+-cmcc-s1(-trial)?$'; then
    echo 'Expected the S1 Speaker OS kernel' >&2; exit 2
fi
echo "CMCC-S1 kernel=$kernel"
case "$kernel" in
    *-trial)
        grep -qw 'rdinit=/init' proc/cmdline || missing trial-boot
        if grep -q '^mtd[0-9]' proc/mtd 2>/dev/null || [ -e sys/class/mtd/mtd0 ] ||
            [ -e sys/class/ubi/ubi0 ] || [ -e run/cmcc-settings-ready ]; then
            missing unexpected-storage
        fi ;;
    *)
        if grep -qw 'rdinit=/init' proc/cmdline; then
            echo 'mode=RAM with NAND driver'
        else
            grep -Eq ' /run/cmcc-s1-data ubifs .*noexec' proc/mounts &&
                [ -e run/cmcc-settings-ready ] || missing persistent-data
        fi ;;
esac
[ "$(cat sys/devices/system/cpu/online)" = '0-3' ] || missing four-cpus
attribute() {
    cat "$1" 2>/dev/null || :
}
policy=sys/devices/system/cpu/cpufreq/policy0
freq=$(attribute "$policy/scaling_cur_freq")
governor=$(attribute "$policy/scaling_governor")
echo "scaling_cur_freq=$freq scaling_governor=$governor"
case "$freq" in ''|*[!0-9]*|0) missing scaling_cur_freq ;; esac
[ "$governor" = schedutil ] || missing scaling_governor
[ "$(attribute "$policy/scaling_driver")" = scpi-cpufreq ] || missing scaling_driver
[ "$(attribute "$policy/related_cpus")" = '0 1 2 3' ] || missing shared-cpu-policy
# The S1 driver can also register these trips when U-Boot supplies an older
# tree. Check the live CPU cooling bindings, without emulating a hot sensor.
check_thermal() {
    zone=
    for path in sys/class/thermal/thermal_zone*; do
        [ "$(attribute "$path/type")" = aml_thermal ] || continue
        [ -z "$zone" ] || return 1
        zone=$path
    done
    [ -n "$zone" ] && [ "$(attribute "$zone/mode")" = enabled ] || return 1
    temp=$(attribute "$zone/temp")
    case "${temp#-}" in ''|*[!0-9]*) return 1 ;; esac
    echo "thermal_mC=$temp"
    [ "$temp" -ge -40000 ] && [ "$temp" -lt 90000 ] || return 1
    for index in 0 1 2; do
        trip=$zone/trip_point_$index
        kind=passive
        [ "$index" -ne 2 ] || kind=critical
        [ "$(attribute "${trip}_type")" = "$kind" ] &&
            [ "$(attribute "${trip}_temp")" = "$((70000 + 10000 * index))" ] &&
            [ "$(attribute "${trip}_hyst")" = 5000 ] || return 1
    done
    warm=0 high=0
    for link in "$zone"/cdev*_trip_point; do
        device=${link%_trip_point}
        [ "$(attribute "$device/type")" = cpufreq-cpu0 ] || continue
        case "$(attribute "$link")" in 0) warm=1 ;; 1) high=1 ;; esac
    done
    [ "$warm$high" = 11 ] || return 1
    echo 'thermal=aml_thermal cpu_cooling=70,80 critical=90'
}
check_thermal || missing scpi-thermal
grep -qx keys sys/class/input/event*/device/name 2>/dev/null || missing adc-keys
count=0
for path in sys/class/leds/ring:channel-??/brightness; do
    [ -r "$path" ] && count=$((count+1))
done
echo "led_channels=$count"
[ "$count" = 36 ] || missing led-channels
read_control() {
    if [ "$fixture" = yes ]; then
        cat "fixture/$1" 2>/dev/null
    else
        /usr/bin/amixer -D hw:CMCCS1 cget "name=$2" 2>/dev/null
    fi
}
check_mixer() {
    media=$(read_control media 'CMCC Media Playback Volume') || return 1
    mic=$(read_control mic 'CMCC Mic Capture Switch') || return 1
    printf '%s\n' "$media" | grep -Eq 'type=INTEGER,access=rw[^,]*,values=2,min=0,max=255,' || return 1
    printf '%s\n' "$mic" | grep -Eq 'type=BOOLEAN,access=rw[^,]*,values=2$' || return 1
    gain=$(printf '%s\n' "$media" | awk -F '[=,]' '/^  : values=[0-9]+,[0-9]+$/ && $2 == $3 && $2 <= 255 {print $2}')
    switch=$(printf '%s\n' "$mic" | awk -F '[=,]' '/^  : values=(on,on|off,off)$/ {print $2}')
    case "$gain" in ''|*[!0-9]*) return 1 ;; esac
    echo "media_gain=$gain mic_switch=$switch mic_gate=$gate"
    case "$switch/$gate" in on/open|off/closed) return 0 ;; *) return 1 ;; esac
}
fixture=no
[ "$#" = 0 ] || fixture=yes
gate=open
[ ! -e run/cmcc-mic-muted ] || gate=closed
if [ "$(cat proc/asound/card0/id 2>/dev/null || :)" = CMCCS1 ]; then
    check_mixer || missing mixer-readback
else
    missing sound-card
fi
for node in sound/pcmC0D0p sound/pcmC0D1c sound/pcmC0D5c net/usb0 net/wlan0 bluetooth/hci0; do
    [ -d "sys/class/$node" ] || missing "$node"
done
awk '/^(MemTotal|MemAvailable):/ {print $1, $2, "KiB"}' proc/meminfo
# Filter comm with shell built-ins before starting readlink for a matching process.
for service in cmcc-web cmcc-sserverd linux-voice-assistant-cpp pulseaudio cmcc-kws; do
    count=0
    short=$service
    [ "$service" != linux-voice-assistant-cpp ] || short=linux-voice-ass
    for comm in proc/[0-9]*/comm; do
        { read -r name <"$comm"; } 2>/dev/null || continue
        [ "$name" = "$short" ] || continue
        directory=${comm%/comm}
        [ "$(readlink "$directory/exe" 2>/dev/null || :)" = "/usr/bin/$service" ] || continue
        count=$((count+1))
        if ! awk -v name="$service" '
            /^(Pss|RssAnon|VmHWM|Threads):/ && $2 ~ /^[0-9]+$/ { stat[$1]=$2; fields++ }
            END {
                if (fields != 4) exit 1
                print name, "PssKiB=" stat["Pss:"], "RssAnonKiB=" stat["RssAnon:"], \
                      "VmHWMKiB=" stat["VmHWM:"], "threads=" stat["Threads:"]
                if (name == "cmcc-kws" && stat["Threads:"] != 1) exit 1
            }' "$directory/status" "$directory/smaps_rollup"; then missing "$service-stats"; fi
    done
    expected=1
    if [ "$service/$gate" = cmcc-kws/closed ]; then
        expected=0
        echo "cmcc-kws muted count=$count"
    fi
    [ "$count" = "$expected" ] || missing "$service-count=$count"
done
echo "S1 inventory failed_checks=$failures"
[ "$failures" = 0 ]

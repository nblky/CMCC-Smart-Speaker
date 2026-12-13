#!/bin/sh
set -eu
export PATH=/bin:/usr/bin
policy=/sys/devices/system/cpu/cpufreq/policy0
trap 'echo powersave > "$policy/scaling_governor"' EXIT
echo 1200000 > "$policy/scaling_max_freq"
echo performance > "$policy/scaling_governor"
/etc/init.d/S40cmcc-s1-audio start
aplay --fatal-errors -q -D cmcc_speaker -t raw -f S16_LE -c 2 -r 48000 -d 6 /dev/zero &
playback=$!
arecord --fatal-errors -q -D cmcc_array -t raw -f S32_LE -c 10 -r 48000 -d 5 /dev/null &
capture=$!

sample() {
    echo "$1" > "$policy/scaling_max_freq"
    /bin/busybox usleep 500000
    read -r khz < "$policy/scaling_cur_freq"
    read -r adc < /sys/bus/iio/devices/iio:device0/in_voltage0_raw
    read -r temp < /sys/class/thermal/thermal_zone0/temp
    read -r b d < /proc/s1_pwm
    echo "DVFS PWM khz=$khz B=$b D=$d"
    echo "DVFS audio target=$1 actual=$khz adc=$adc temp_mC=$temp"
    [ "$khz" = "$1" ] && [ "$temp" -gt 0 ] && [ "$temp" -lt 65000 ] || exit 1
    for pcm in pcm0p pcm1c pcm5c; do
        /bin/busybox grep -q 'state: RUNNING' "/proc/asound/card0/$pcm/sub0/status"
    done
    echo "DVFS PASS $khz kHz playback=running pdm=running reference=running"
}

sample 1200000
for mhz in 1296 1416 1488; do
    if [ "$mhz" -le "$s1_bl301_top" ]; then sample "${mhz}000"; fi
done
if [ "$s1_bl301_top" -gt 1200 ]; then sample 1200000; fi
wait "$capture"
wait "$playback"
echo 'DVFS audio duplex completed'

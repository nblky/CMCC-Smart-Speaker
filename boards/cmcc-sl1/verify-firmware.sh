#!/bin/sh
# Exercise the release SquashFS through the UBI block device on simulated NAND.
set -eu
board=$(cd "$(dirname "$0")" && pwd)
out=$(cd "${1:-$board/../../out/cmcc-sl1}" && pwd)
kernel=${2:-$out/nandsim-Image}
test -f "$kernel" && test -s "$kernel" || { echo "Missing test kernel: $kernel" >&2; exit 1; }
for image in BOOTIMG2.itb ROOTFS2.ubi SHA256SUMS; do
    test -s "$out/firmware/$image" || { echo "Missing $image; run make firmware BOARD=cmcc-sl1" >&2; exit 1; }
done
(cd "$out/firmware" && shasum -a 256 -c SHA256SUMS)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/init" <<'INIT'
#!/bin/busybox sh
set -eu
export PATH=/bin:/sbin
/bin/busybox --install -s /bin
export PATH=/sbin:/bin
mount -t devtmpfs none /dev
mount -t proc proc /proc
mount -t sysfs sys /sys
test "$(cat /sys/class/mtd/mtd0/name)" = 'NAND simulator partition 0'
test "$(cat /sys/class/mtd/mtd0/size)" = 6029312
test "$(cat /sys/class/mtd/mtd1/name)" = 'NAND simulator partition 1'
test "$(cat /sys/class/mtd/mtd1/size)" = 47185920
flash_erase /dev/mtd0 0 0
nandwrite -q -p /dev/mtd0 /boot.itb
size=$(wc -c </boot.itb)
nanddump -q --omitoob --length "$size" -f /tmp/nand-pages /dev/mtd0
head -c "$size" /tmp/nand-pages >/tmp/boot-readback
cmp /boot.itb /tmp/boot-readback
rm /boot.itb /tmp/nand-pages /tmp/boot-readback
echo CMCC_SL1_BOOTIMG2_READBACK_OK
test "$(cat /sys/block/vda/ro)" = 1
dd if=/dev/vda of=/tmp/image bs=131072
ubiformat /dev/mtd1 -q -y -O 2048 -f /tmp/image
rm /tmp/image
ubiattach /dev/ubi_ctrl -m 1 -O 2048
ubinfo /dev/ubi0_0
ubidetach /dev/ubi_ctrl -m 1
ubiattach /dev/ubi_ctrl -m 1 -O 2048
test "$(cat /sys/class/ubi/ubi0_0/type)" = static
test "$(cat /sys/class/ubi/ubi0_0/name)" = rootfs
ubiblock --create /dev/ubi0_0
mount -t squashfs -o ro /dev/ubiblock0_0 /rootfs
# Exercise the image's own loader, web application and CLI.
for path in dev sys proc; do mount --bind "/$path" "/rootfs/$path"; done
mount -t tmpfs tmpfs /rootfs/run
mount -t tmpfs tmpfs /rootfs/tmp
chroot /rootfs /bin/sh -exc '
    export PATH=/usr/sbin:/usr/bin:/sbin:/bin
    . /etc/default/cmcc-web
    test "$CMCC_MODEL" = CMCC-SL1
    test "$(/sbin/sysctl -n kernel.osrelease)" = "$(uname -r)"
    test "$(/sbin/sysctl -n kernel.version)" = "$(uname -v)"
    mkdir -p /run/sl1-radio-nvram /run/cmcc-config
    # Fixture for the six-byte Gen2 WLAN address, also usable before wlan0 appears.
    printf "\000\000\000\000\002\021\042\063\252\274" >/run/sl1-radio-nvram/WIFI
    test "$(/opt/cmcc-web/default-receiver-name)" = SL1-Speaker-AABC
    test "$(/opt/cmcc-web/default-receiver-name airplay)" = SL1-AirPlay-AABC
    test "$(/opt/cmcc-web/default-receiver-name dlna)" = SL1-DLNA-AABC
    touch /run/cmcc-settings-ready
    echo "{\"operation\":false,\"startup\":true}" >/run/cmcc-config/sounds.json
    /usr/bin/cmcc-web load-sounds
    test -e /run/cmcc-operation-sounds-off
    test ! -e /run/cmcc-startup-chime-off
    test -x /sbin/init
    for path in /usr/bin/linux-voice-assistant-cpp /opt/cmcc-factory-wake/run /usr/bin/sl1-panel /usr/bin/bluealsa; do test -x "$path"; done
    command -v wpa_cli
    /usr/bin/linux-voice-assistant-cpp --help 2>&1 | grep -q -- --capture-channels
    /usr/bin/shairport-sync -V
    /usr/bin/gmediarender --version
    # With no soundcard, the packaged ALSA configuration must still resolve null.
    /usr/bin/aplay -L | grep -qx null
    /opt/cmcc-factory-wake/run --pcm </dev/null
    ip link set lo up
    export CMCC_USB_IP=127.0.0.1 CMCC_USB_PEER=127.0.0.1
    CMCC_WEB_ADDR=127.0.0.1:8080 /usr/bin/cmcc-web >/run/test.log 2>&1 &
    for i in $(seq 1 30); do
        if wget -qO /tmp/page http://127.0.0.1:8080/; then break; fi
        sleep .2
    done
    grep -q "<title>CMCC-SL1</title>" /tmp/page
    wget -qO /tmp/voice http://127.0.0.1:8080/api/voice
    wget -qO /tmp/sounds http://127.0.0.1:8080/api/sound-settings
    grep -q "\"operation\":false" /tmp/sounds
    grep -q "\"startup\":true" /tmp/sounds
    grep -q "和苗和苗" /tmp/voice
    grep -q "\"wakeAvailable\":true" /tmp/voice

    # Supply virtual ALSA endpoints in this guest to exercise the network services.
    mkdir -p /run/cmcc-ha /run/cmcc-ha-data/conf
    echo "pcm.cmcc_array { type null }" >/tmp/asound.conf
    ALSA_CONFIG_PATH=/tmp/asound.conf /usr/bin/linux-voice-assistant-cpp \
        --name "$CMCC_MODEL" --port 6053 --preferences-file /data/conf/preferences.json \
        --audio-device null --capture-alsa-device cmcc_array --capture-channels "$CMCC_CAPTURE_CHANNELS" \
        --capture-ref-channels "$CMCC_REF_CHANNELS" --voice-backend ha --wakeword-models hemiaohemiao \
        >/tmp/voice.log 2>&1 &
    for attempt in $(seq 1 50); do
        wget -qO /tmp/services http://127.0.0.1:8080/api/integrations
        if grep -q "\"esphome\":true" /tmp/services && grep -q "\"sendspin\":true" /tmp/services; then break; fi
        sleep .2
    done
    cat /tmp/voice.log /tmp/services
    grep -q "\"esphome\":true" /tmp/services
    grep -q "\"sendspin\":true" /tmp/services
'
echo CMCC_SL1_BUILDROOT_VERIFIED
poweroff -f
INIT
chmod +x "$work/init"
docker run --rm --network none --platform linux/arm64 -v "$work:/out" \
    -v "$out/firmware/BOOTIMG2.itb:/boot.itb:ro" cmcc-speaker-sl1-ubi:local sh -ec '
    mkdir /stage && cd /stage
    mkdir bin sbin dev sys proc lib tmp rootfs
    cp /bin/busybox bin/
    cp /lib/ld-musl-aarch64.so.1 lib/
    ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
    for tool in flash_erase nanddump nandwrite ubiattach ubiblock ubidetach ubiformat ubinfo; do
        cp "/usr/sbin/$tool" sbin/
    done
    cp /boot.itb .
    cp /out/init .
    mknod dev/console c 5 1
    find . | cpio -o -H newc | gzip -1 > /out/init.gz'
python3 - "$kernel" "$work/init.gz" "$out/firmware/ROOTFS2.ubi" <<'PY'
import subprocess
import sys
kernel,initrd,image=sys.argv[1:]
with open(image,"rb") as volume:
    result=subprocess.run(["qemu-system-aarch64","-M","virt","-cpu","cortex-a53","-m","512M",
        "-nographic","-nic","none","-monitor","none","-no-reboot","-kernel",kernel,"-initrd",initrd,
        "-append","console=ttyAMA0 rdinit=/init panic=-1 nandsim.parts=46,360 nandsim.id_bytes=0xec,0xf1,0x00,0x95,0x40",
        "-drive",f"file=/dev/fd/{volume.fileno()},if=none,format=raw,readonly=on,id=input",
        "-device","virtio-blk-device,drive=input"], pass_fds=(volume.fileno(),),stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,stderr=subprocess.STDOUT,timeout=180)
log=result.stdout.decode(errors="replace")
print(log)
if result.returncode or "CMCC_SL1_BUILDROOT_VERIFIED" not in log.splitlines():
    sys.exit("Simulated NAND verification failed")
PY

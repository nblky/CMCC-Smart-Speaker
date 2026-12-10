"""Run the signed service installer on disposable NAND seeded from a unit's stock backup."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

board = Path(__file__).resolve().parents[1]
out = board.parents[1] / "out/cmcc-sl1"
raw = Path(sys.argv[1]).resolve()
tools = out / "tools/sl1-flash-tools-arm64.tar.gz"
with tempfile.TemporaryDirectory() as folder:
    tmp = Path(folder)
    with zipfile.ZipFile(out / "firmware/CMCC-SL1-factory-install.zip") as kit:
        for name in ("backup.py", "descramble.py", "partitions.json", "install.sh",
                     "ROOTFS2.ubi", "BOOTIMG2.itb", "UBOOT-cold.gfh"):
            (tmp / name).write_bytes(kit.read(name))
    sys.path.insert(0, folder)
    from backup import audit
    logical = tmp / "stock.bin"
    receipt = audit(raw, logical)
    parts = json.loads((tmp / "partitions.json").read_bytes())["partitions"]
    for p in parts:
        if p["sha256"] != receipt["partitions"][p["name"]]:
            sys.exit(f"fixture is not the reference factory backup: {p['name']}")
    # Only public stock boot/system and MISC are needed in the guest. Use a blank
    # fixture for the unit-specific calibration and user data in the test flash.
    with logical.open("rb") as f:
        for p in parts:
            if p["name"] in ("UBOOT", "MISC", "BOOTIMG1", "ROOTFS1"):
                f.seek(p["start"])
                (tmp / (p["name"] + ".stock")).write_bytes(f.read(p["size"]))
    (tmp / "init").write_text("""#!/bin/busybox sh
set -eu
trap 'poweroff -f' EXIT
/bin/busybox --install -s /bin
export PATH=/test-tools:/sbin:/bin
mount -t devtmpfs none /dev
mount -t proc none /proc
mount -t sysfs none /sys
echo 'CMCC SL1' >/tmp/machine
mount --bind /tmp/machine /sys/firmware/devicetree/base/model
for item in 1:UBOOT 2:NVRAM 3:BOOTIMG1 4:BOOTIMG2 6:MISC 8:ROOTFS1 9:ROOTFS2; do
    num=${item%:*}
    name=${item#*:}
    echo "$name" >"/tmp/name$num"
    mount --bind "/tmp/name$num" "/sys/class/mtd/mtd$num/name"
    if [ -f "/fixtures/$name.stock" ]; then
        nandwrite -q -p "/dev/mtd$num" "/fixtures/$name.stock"
        rm "/fixtures/$name.stock"
    fi
done
echo 'sl1.maintenance=1' >/tmp/cmdline
mount --bind /tmp/cmdline /proc/cmdline
sh /fixtures/install.sh
for entry in 1:UBOOT 3:BOOTIMG1 6:MISC 8:ROOTFS1; do
    num=${entry%:*}
    name=${entry#*:}
    if [ "$name" != UBOOT ]; then
        echo "$(cat /fixtures/$name.sha)  /dev/mtd${num}ro" | sha256sum -c -
    fi
done
echo SL1_FACTORY_SIMULATED_OK
""")
    for p in parts:
        (tmp / (p["name"] + ".sha")).write_text(p["sha256"])
    (tmp / "wget").write_text("""#!/bin/busybox sh
set -eu
out=-
data=
while [ "$#" -gt 1 ]; do
    case "$1" in
        -q) shift;;
        -T) shift 2;;
        -O) out=$2; shift 2;;
        --post-file) data=$2; shift 2;;
        --post-data) shift 2;;
        *) exit 2;;
    esac
done
case "$1" in
    */state/*) echo new;;
    */backup/*) echo "$(cat /fixtures/UBOOT.sha)  $data" | sha256sum -c -;;
    */event/*) :;;
    *) cp "/fixtures/${1##*/}" "$out";;
esac
""")
    for name in ("wget", "init"):
        (tmp / name).chmod(0o755)
    subprocess.run(["docker","run","--rm","--network","none","--platform","linux/arm64",
                    "-v",f"{tmp}:/in","-v",f"{tools}:/tools:ro", "cmcc-speaker-sl1-ubi:local",
                    "sh","-ec", """
mkdir -p /stage && cd /stage && mkdir bin sbin lib dev proc sys tmp fixtures test-tools
cp /bin/busybox bin/ && cp /lib/ld-musl-aarch64.so.1 lib/
ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
tar -xzf /tools -C /tmp && cp /tmp/sl1-flash-tools/ubi* /tmp/sl1-flash-tools/nand* /tmp/sl1-flash-tools/flash_erase sbin/
cp /in/init . && cp /in/wget test-tools/ && cp /in/*.stock /in/*.sha /in/install.sh /in/ROOTFS2.ubi /in/BOOTIMG2.itb /in/UBOOT-cold.gfh fixtures/
mknod dev/console c 5 1 && find . | cpio -o -H newc | gzip -1 >/in/init.gz
"""], check=True)
    cmd = ["qemu-system-aarch64","-M","virt","-cpu","cortex-a53","-m","768M","-nographic","-no-reboot",
           "-nic","none","-monitor","none","-kernel",str(out / "nandsim-Image"),"-initrd",str(tmp / "init.gz"),
           "-append","console=ttyAMA0 rdinit=/init panic=-1 nandsim.parts=6,4,8,46,46,4,4,24,360,360,153 nandsim.id_bytes=0xec,0xf1,0x00,0x95,0x40"]
    result = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=160)
    log = result.stdout.decode(errors="replace")
    (out / "factory/simulation.log").write_text(log)
    if result.returncode or "SL1_FACTORY_SIMULATED_OK" not in log.splitlines():
        sys.exit(log[-1600:])
    print("SL1_FACTORY_SIMULATED_OK")

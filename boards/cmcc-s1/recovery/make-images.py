#!/usr/bin/env python3

import argparse
import hashlib
from pathlib import Path
import runpy
import shutil
import subprocess


board = Path(__file__).resolve().parents[1]
pack = runpy.run_path(str(board / "post-image.py"))["android_boot_image"]
partitions = "/soc/bus@ffe00000/nand-controller@7800/nand@0/partitions"


def partitions_for_upgrade(dtb):
    def set_fdt(*args):
        subprocess.run(["fdtput", *args], check=True)

    for name, offset, length in (("misc", "1000000", "200000"),
                                 ("recovery", "1400000", "1000000")):
        node = f"{partitions}/partition@{offset}"
        set_fdt("-c", dtb, node)
        set_fdt("-t", "s", dtb, node, "label", name)
        set_fdt("-t", "x", dtb, node, "reg", offset, length)
        if name == "recovery":
            set_fdt(dtb, node, "read-only")
    # The stock boot loader can supply the same DTB to both kernels.
    for offset in ("2400000", "3300000"):
        set_fdt("-d", dtb, f"{partitions}/partition@{offset}", "read-only")


def main():
    parser = argparse.ArgumentParser(description="Create S1 recovery and matching boot images")
    parser.add_argument("kernel", type=Path)
    parser.add_argument("release", type=Path)
    parser.add_argument("public", type=Path)
    args = parser.parse_args()
    key = args.public.read_bytes()
    if len(key) != 32:
        parser.error("expected the 32-byte S1 Ed25519 public key")
    args.release.mkdir(exist_ok=True)
    dtb_path = args.release / "linux.dtb"
    shutil.copyfile(args.kernel / "meson-axg-cmcc-s1.dtb", dtb_path)
    partitions_for_upgrade(dtb_path)
    dtb = dtb_path.read_bytes()
    kernel = (args.kernel / "Image.gz").read_bytes()
    ramdisk = (args.release / "recovery.cpio.gz").read_bytes()
    args_common = "console=ttyAML0,115200 earlycon panic=5"
    # Older installs boot with a separate _aml_dtb. Use a named reservation
    # so ramoops can only map memory that Linux successfully set aside.
    # Disable both 4 KiB defaults so the two 128 KiB regions fit exactly.
    # The stock loader prepends quiet. Keep informational shutdown markers.
    logs = (" loglevel=7 reserve_mem=256K:64M:s1log ramoops.mem_name=s1log"
            " ramoops.record_size=131072 ramoops.console_size=131072"
            " ramoops.ftrace_size=0 ramoops.pmsg_size=0")
    pack(args.release / "boot.img", kernel, b"", dtb,
         args_common + " ubi.mtd=system,2048 root=ubi0:rootfs rootfstype=ubifs ro init=/sbin/init" + logs,
         kernel_address=0x02000000)
    label = ("S1R-" + hashlib.sha256(key).hexdigest()[:12]).encode("ascii")
    for name, options in (("recovery.img", ""), ("recovery-ram-test.img", " cmcc_s1_recovery_test=1")):
        path = args.release / name
        pack(path, kernel, ramdisk, dtb, args_common + " rdinit=/init cmcc_s1_recovery=1" + options,
             kernel_address=0x02000000, name=label)
        if path.stat().st_size >= 16 << 20:
            parser.error(f"{name} exceeds the S1 recovery image limit")


if __name__ == "__main__":
    main()

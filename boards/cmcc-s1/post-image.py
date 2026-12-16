#!/usr/bin/env python3

"""Package the CMCC-S1 images in the stock U-Boot's Android boot format."""

import gzip
import hashlib
from pathlib import Path
import struct
import sys


PAGE_SIZE = 2048
BOOT_PARTITION_SIZE = 15 * 1024 * 1024
SYSTEM_PARTITION_SIZE = 98 * 1024 * 1024
CONSOLE = "console=ttyS0,115200 earlycon=aml_uart,0xff803000"
# Some installed loaders use a separate DTB. Only map RAM reserved by Linux.
NAND_CMDLINE = ("console=ttyAML0,115200 earlycon panic=5"
                " ubi.mtd=system,2048 root=ubi0:rootfs rootfstype=ubifs ro init=/sbin/init"
                " loglevel=7 reserve_mem=256K:64M:s1log ramoops.mem_name=s1log"
                " ramoops.record_size=131072 ramoops.console_size=131072"
                " ramoops.ftrace_size=0 ramoops.pmsg_size=0")


def android_boot_image(destination, kernel, ramdisk, dtb, command_line, *,
                       kernel_address=0x01080000, name=b""):
    payloads = (kernel, ramdisk, dtb)
    header = struct.pack(
        "<8s10I16s512s",
        b"ANDROID!", len(kernel), kernel_address, len(ramdisk), 0x01000000,
        len(dtb), 0x00F00000, 0x100, PAGE_SIZE, 0, 0,
        name, command_line.encode("ascii"),
    )
    image_id = hashlib.sha1()
    for payload in payloads:
        image_id.update(payload)
        image_id.update(struct.pack("<I", len(payload)))
    header += image_id.digest().ljust(32, b"\0")
    data = b"".join(blob + bytes(-len(blob) % PAGE_SIZE) for blob in (header, *payloads))
    if destination.name == "boot.img" and len(data) > BOOT_PARTITION_SIZE:
        raise SystemExit("boot.img exceeds the 15 MiB boot partition")
    temporary = destination.with_suffix(".img.tmp")
    temporary.write_bytes(data)
    temporary.replace(destination)


def main():
    images = Path(sys.argv[1])
    kernel = (images / "Image").read_bytes()
    if kernel[56:60] != b"ARM\x64":
        raise SystemExit("Expected an uncompressed arm64 kernel Image")
    kernel = gzip.compress(kernel, compresslevel=9, mtime=0)
    rootfs = images / "rootfs.ubi"
    if rootfs.stat().st_size > SYSTEM_PARTITION_SIZE:
        raise SystemExit("rootfs.ubi exceeds the 98 MiB system partition")
    android_boot_image(
        images / "boot.img", kernel, b"", (images / "axg_cmcc_s1.dtb").read_bytes(),
        CONSOLE + " ubi.mtd=system root=/dev/ubi0_0 rootfstype=ubifs rw rootwait",
    )
    android_boot_image(
        images / "boot-ram.img", kernel, (images / "rootfs.cpio.gz").read_bytes(),
        (images / "axg_cmcc_s1_ram.dtb").read_bytes(), CONSOLE + " rdinit=/init",
    )


if __name__ == "__main__":
    main()

#!/usr/bin/env python3

import argparse
from pathlib import Path
import runpy
import shutil


BOARD = Path(__file__).resolve().parent
pack = runpy.run_path(str(BOARD / "post-image.py"))
COMMON_CMDLINE = "console=ttyAML0,115200 earlycon panic=5"
NAND_CMDLINE = COMMON_CMDLINE + " ubi.mtd=system,2048 root=ubi0:rootfs rootfstype=ubifs ro init=/sbin/init"
# While the compressed archive is reserved, the default tmpfs limit on this
# 256 MiB board is smaller than the full Buildroot filesystem.
RAM_CMDLINE = COMMON_CMDLINE + " rdinit=/init rootfstype=ramfs"
# Use a RAM window above the reserved secure-monitor area at 0x05000000.
RAM_BOOT_ADDRESS = 0x06000000
RAM_BOOT_LIMIT = 0x09000000


def main():
    parser = argparse.ArgumentParser(description="Build S1 Android boot images and Amlogic payloads")
    parser.add_argument("output", type=Path)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--stock-dir", type=Path)
    mode.add_argument("--ram-rootfs", type=Path, help="Build only boot-ram.img using this initramfs")
    args = parser.parse_args()
    out = args.output
    kernel = (out / "kernel/Image.gz").read_bytes()
    dtb = (out / "kernel/meson-axg-cmcc-s1.dtb").read_bytes()
    rootfs = out / "rootfs/rootfs.ubi"
    if args.ram_rootfs is None and not 0 < rootfs.stat().st_size <= pack["SYSTEM_PARTITION_SIZE"]:
        parser.error("rootfs.ubi exceeds the CMCC-S1 system partition")
    images = out / "images"
    images.mkdir(exist_ok=True)

    ramdisk = (args.ram_rootfs or out / "rootfs/rootfs.cpio.xz").read_bytes()
    if args.ram_rootfs is not None and not ramdisk.startswith(b"\xfd7zXZ\x00"):
        parser.error("Expected an XZ-compressed S1 initramfs")
    page = pack["PAGE_SIZE"]
    payload_size = page + sum((len(blob) + page - 1) // page * page for blob in (kernel, ramdisk, dtb))
    if payload_size > RAM_BOOT_LIMIT - RAM_BOOT_ADDRESS:
        parser.error("RAM boot image exceeds its 48 MiB load window")
    pack["android_boot_image"](images / "boot-ram.img", kernel, ramdisk, dtb,
                               RAM_CMDLINE, kernel_address=0x02000000)
    if args.ram_rootfs is not None:
        return
    pack["android_boot_image"](images / "boot.img", kernel, b"", dtb,
                               NAND_CMDLINE, kernel_address=0x02000000)
    shutil.copyfile(rootfs, images / "system.ubi")
    (images / "linux.dtb").write_bytes(dtb)
    if args.stock_dir is not None:
        payloads = out / "payloads"
        payloads.mkdir(exist_ok=True)
        for name in ("boot.img", "system.ubi", "linux.dtb"):
            shutil.copyfile(images / name, payloads / name)
        for name in ("u-boot.bin.usb.bl2", "u-boot.bin.usb.tpl", "boot-multidtb.img"):
            shutil.copyfile(args.stock_dir / name, payloads / name)
        shutil.copyfile(BOARD / "platform.conf", payloads / "platform.conf")


if __name__ == "__main__":
    main()

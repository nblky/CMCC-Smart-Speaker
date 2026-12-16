#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Build the standalone CMCC-MINI S1I first-install ZIP from verified build outputs."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import runpy
import shutil
import struct
import subprocess
import tarfile
import tempfile
import zipfile
import zlib

HERE = Path(__file__).resolve().parent
USB = HERE.parent / "usb"


def entries(archive):
    data = gzip.decompress(archive.read_bytes())
    files = {}
    offset = 0
    while data[offset:offset + 6] == b"070701":
        size = int(data[offset + 54:offset + 62], 16)
        name_size = int(data[offset + 94:offset + 102], 16)
        offset += 110
        name = data[offset:offset + name_size - 1].decode().removeprefix("./")
        offset = (offset + name_size + 3) & ~3
        files[name] = data[offset:offset + size]
        offset = (offset + size + 3) & ~3
    return files


def verify_recovery(image):
    header, data = image[:64], image[64:]
    magic, crc, _, size, load, entry, data_crc = struct.unpack(">7I", header[:28])
    label = b"CMCC-MINI-S1I-REC-v2"
    if (magic != 0x27051956 or size != len(data) or load != 0x81f00000 or entry != load
            or zlib.crc32(header[:4] + bytes(4) + header[8:]) != crc
            or zlib.crc32(data) != data_crc or header[28:32] != bytes((5, 5, 2, 0))
            or header[32:].rstrip(bytes(1)) != label):
        raise ValueError("Invalid MINI S1I Recovery image or protocol")


def install_windows_runtime(root, sources):
    for line in (HERE / "windows-sources.lock").read_text().splitlines():
        sha, name, _ = line.split()
        if hashlib.sha256((sources / name).read_bytes()).hexdigest() != sha:
            raise ValueError(f"{name} failed SHA-256 validation")
    libusb = sources / "libusb-1.0.30.7z"
    with tarfile.open(sources / "libusb-1.0.30.tar.bz2") as archive:
        with archive.extractfile("libusb-1.0.30/COPYING") as license_file:
            (root / "libusb-COPYING.txt").write_bytes(license_file.read())
    shutil.copy2(HERE / "windows-sources.lock", root / "runtime-sources.txt")
    for architecture, library in (("amd64", "MS64"), ("arm64", "ARM64")):
        runtime = root / "runtime" / architecture.upper()
        with zipfile.ZipFile(sources / f"python-3.13.11-embed-{architecture}.zip") as archive:
            archive.extractall(runtime)
        dll = f"VS2025/{library}/dll/libusb-1.0.dll"
        with (runtime / "libusb-1.0.dll").open("wb") as out:
            subprocess.run(["bsdtar", "-xOf", libusb, dll], stdout=out, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("output", "stock_uboot", "llvm_bin", "package", "recovery"):
        parser.add_argument(name, type=Path)
    parser.add_argument("--windows-deps", type=Path)
    parser.add_argument("--transition-dir", type=Path, help="Build a Recovery-only migration kit")
    args = parser.parse_args()
    ram_boot = runpy.run_path(str(USB / "ram-boot.py"))
    recovery = args.recovery.read_bytes()
    verify_recovery(recovery)
    files = entries(args.output / "installer.cpio.gz")
    if files.get("etc/minis1-recovery.uImage") != recovery:
        raise ValueError("Installer initramfs contains a different Recovery")
    if not 0 < args.package.stat().st_size <= 48 << 20:
        raise ValueError("Release exceeds the 48 MiB RAM upload limit")
    with tarfile.open(args.package, "r:gz") as package:
        with package.extractfile("manifest.json") as manifest:
            metadata = json.load(manifest)
            if metadata["model"] != "CMCC-MINI S1I" or metadata["format"] != "cmcc-mini-s1i-recovery-v2":
                raise ValueError("Expected a MINI S1I v2 release")
            version = metadata["version"]
    folder = "CMCC-MINI-S1I-Recovery-Only" if args.transition_dir else "CMCC-MINI-S1I-First-Install"
    if args.windows_deps:
        if b"export CMCC_USB_ETHERNET=ncm" not in files.get("etc/default/cmcc-web", b""):
            raise ValueError("Windows requires the NCM RAM installer")
        folder += "-Windows"
    with tempfile.TemporaryDirectory(dir=args.output) as temp:
        base = Path(temp)
        root = base / folder
        root.mkdir()
        guide = "Recovery.md" if args.transition_dir else ("Windows.md" if args.windows_deps else "README.md")
        for name in ("flash.py", guide):
            shutil.copy2(HERE / name, root / name)
        if not args.windows_deps:
            shutil.copy2(HERE / "刷机.command", root / "刷机.command")
        if args.windows_deps:
            launcher = (HERE / "Flash.cmd").read_text().replace("\n", "\r\n")
            (root / "Flash.cmd").write_bytes(launcher.encode("ascii"))
            install_windows_runtime(root, args.windows_deps)
        shutil.copy2(USB / "ram-boot.py", root / "ram-boot.py")
        shutil.copy2(args.output / "minis1-installer.bin", root / "minis1-installer.bin")
        shutil.copy2(args.package, root / "firmware.tar.gz")
        wrapper = ram_boot["assemble"](USB / "ddr-wrapper.S", args.llvm_bin, base)
        (root / "ddr.bin").write_bytes(ram_boot["build_stage1"](args.stock_uboot.read_bytes(), wrapper))
        (root / "entry.bin").write_bytes(ram_boot["assemble"](USB / "enter-kernel.S", args.llvm_bin, base))
        (root / "MODE").write_text("recovery-only\n" if args.transition_dir else "install\n")
        payloads = ("ddr.bin", "entry.bin", "minis1-installer.bin", "firmware.tar.gz", "MODE")
        (root / "SHA256SUMS").write_text("".join(
            f"{hashlib.sha256((root / name).read_bytes()).hexdigest()}  {name}\n" for name in payloads))
        (root / "VERSION").write_text(version + "\n")
        output = args.transition_dir or args.output
        output.mkdir(parents=True, exist_ok=True)
        archive = output / (folder + ".zip")
        with zipfile.ZipFile(archive, "w", compression=zipfile.ZIP_DEFLATED) as zip_file:
            for path in sorted(root.rglob("*")):
                if not path.is_file():
                    continue
                zip_file.write(path, path.relative_to(base))
        print(archive)


if __name__ == "__main__":
    main()

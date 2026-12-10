"""Build the service installer from the same authenticated SL1 release as the A/B package."""
import argparse
import hashlib
import json
import os
import subprocess
import tarfile
import tempfile
import zipfile
from pathlib import Path

from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey


def digest(data):
    return hashlib.sha256(data).hexdigest()


def require(condition, message):
    if not condition:
        raise ValueError(message)


def make(out, keys):
    board = Path(__file__).resolve().parents[1]
    stock = {p["name"]: p for p in json.loads((board / "baseline/partitions.json").read_bytes())["partitions"]}
    private = (keys / "private").read_bytes()
    require(len(private) == 64, "expected Go Ed25519 private key")
    signer = Ed25519PrivateKey.from_private_bytes(private[:32])
    pub = (keys / "public").read_bytes()
    require(private[32:] == pub == signer.public_key().public_bytes_raw(), "release key mismatch")
    images = out / "firmware"
    with tarfile.open(images / "CMCC-SL1-ab-update.tar.gz", "r:gz") as update:
        raw = update.extractfile("manifest.json").read()
        signer.public_key().verify(update.extractfile("manifest.sig").read(), raw)
        release = json.loads(raw)
        require((release["model"], release["format"]) == ("CMCC-SL1", "cmcc-sl1-ab-v1"), "wrong release")
        for field, name in (("system", "rootfs.squashfs"), ("boot", "boot.itb")):
            with update.extractfile(name) as payload:
                require(hashlib.file_digest(payload, "sha256").hexdigest() == release[field]["sha256"], name)

    loader = (out / "bootloader-ab/UBOOT-cold.gfh").read_bytes()
    boot = (images / "BOOTIMG2.itb").read_bytes()
    ubi = (images / "ROOTFS2.ubi").read_bytes()
    squash = release["system"]["sha256"]
    # Check the static UBI data volume itself against the signed SquashFS.
    blocks = {}
    require(ubi and len(ubi) % 131072 == 0 and len(ubi) <= stock["ROOTFS2"]["size"], "invalid UBI size")
    for start in range(0, len(ubi), 131072):
        block = ubi[start:start + 131072]
        require(block[:4] == b"UBI#" and block[2048:2052] == b"UBI!", "UBI header")
        require(int.from_bytes(block[16:20], "big") == 2048 and int.from_bytes(block[20:24], "big") == 4096, "UBI offsets")
        vid = block[2048:2112]
        if int.from_bytes(vid[8:12], "big") == 0:
            index = int.from_bytes(vid[12:16], "big")
            size = int.from_bytes(vid[20:24], "big")
            require(vid[5] == 2 and 0 < size <= 126976 and index not in blocks, "invalid static volume")
            blocks[index] = block[4096:4096 + size]
    require(sorted(blocks) == list(range(len(blocks))) and blocks, "incomplete UBI volume")
    require(digest(b"".join(blocks[i] for i in range(len(blocks)))) == squash, "UBI differs from signed rootfs")
    require(digest(boot) == release["boot"]["sha256"] and 0 < len(boot) <= stock["BOOTIMG2"]["size"], "boot image mismatch")
    require(0 < len(loader) <= stock["UBOOT"]["size"], "loader size")
    recorded = (out / "bootloader-ab/SHA256SUMS").read_text().splitlines()
    require(f"{digest(loader)}  UBOOT-cold.gfh" in recorded, "loader build checksum mismatch")
    values = {name: stock[part]["sha256"] for name, part in
              (("stock_lk", "UBOOT"), ("stock_boot", "BOOTIMG1"), ("stock_root", "ROOTFS1"),
               ("blank_root", "ROOTFS2"), ("blank_boot", "BOOTIMG2"), ("stock_misc", "MISC"))}
    values.update(root_hash=digest(ubi), boot_hash=digest(boot), squash_hash=squash, loader_hash=digest(loader),
                  padded_boot=digest(boot.ljust(stock["BOOTIMG2"]["size"], b"\xff")),
                  padded_loader=digest(loader.ljust(stock["UBOOT"]["size"], b"\xff")))
    body = Path(__file__).with_name("install.sh").read_text().split("\n", 1)[1]
    script = ("#!/bin/sh\n" + "".join(f"{k}={v}\n" for k, v in values.items()) + body).encode()
    files = {"ROOTFS2.ubi": ubi, "BOOTIMG2.itb": boot, "UBOOT-cold.gfh": loader, "install.sh": script}
    files.update({"reader.bin": (out / "factory/reader.bin").read_bytes(),
                  "backup.py": (board / "factory/backup.py").read_bytes(),
                  "reader-LICENSE": (board / "factory/reader/LICENSE").read_bytes(),
                  "descramble.py": (board / "tools/vendor/descramble.py").read_bytes(),
                  "partitions.json": (board / "baseline/partitions.json").read_bytes()})
    with tempfile.TemporaryDirectory() as build_dir:
        work = Path(build_dir)
        (work / "install.sh").write_bytes(script)
        require(digest((out / "rootfs/rootfs.squashfs").read_bytes()) == squash, "maintenance input differs from release")
        subprocess.run([str(board / "factory/build-maintenance.sh"), str(out.resolve()), str(work)], check=True)
        files["maintenance.itb"] = (work / "maintenance.itb").read_bytes()
    manifest = dict(format="cmcc-sl1-factory-v1", model="CMCC-SL1", version=release["version"],
                    stockLK=values["stock_lk"], files={k: digest(v) for k, v in files.items()})
    data = json.dumps(manifest, sort_keys=True, separators=(",", ":")).encode()
    path = images / "CMCC-SL1-factory-install.zip"
    with tempfile.NamedTemporaryFile(dir=images, delete=False) as temp:
        try:
            with zipfile.ZipFile(temp, "w", zipfile.ZIP_STORED) as kit:
                kit.writestr("manifest.json", data)
                kit.writestr("manifest.sig", signer.sign(data))
                for name, content in files.items():
                    kit.writestr(name, content)
            temp.flush()
            os.fchmod(temp.fileno(), 0o644)
            os.replace(temp.name, path)
        finally:
            Path(temp.name).unlink(missing_ok=True)
    print(path)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    parser.add_argument("keys", type=Path)
    args = parser.parse_args()
    make(args.output, args.keys)

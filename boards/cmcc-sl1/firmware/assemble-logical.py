"""Assemble an offline, same-unit NAND main-area image with custom BOOTIMG1 and ROOTFS1."""
import argparse
import hashlib
import json
import os
import tempfile
from pathlib import Path

baseline = Path(__file__).resolve().parents[1] / "baseline" / "partitions.json"


def assemble(stock, boot, root, output):
    layout = json.loads(baseline.read_text())
    original = stock.read_bytes()
    if hashlib.sha256(original).hexdigest() != layout["logical_sha256"]:
        raise ValueError("Input must be this CMCC_SL1's verified descrambled, 128 MiB main area")
    changes = {"BOOTIMG1": boot.read_bytes(), "ROOTFS1": root.read_bytes()}
    if changes["BOOTIMG1"][:4] != bytes.fromhex("d00dfeed") or changes["ROOTFS1"][:4] != b"UBI#":
        raise ValueError("Expected a FIT boot image and a UBI root volume")
    if len(changes["ROOTFS1"]) % 131072:
        raise ValueError("The UBI must contain whole physical eraseblocks")
    output.parent.mkdir(parents=True, mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        candidate = Path(tmp) / "image"
        with candidate.open("wb") as out:
            out.write(original)
            for p in layout["partitions"]:
                if p["name"] in changes:
                    content = changes[p["name"]]
                    if len(content) > p["size"]:
                        raise ValueError(f"{p['name']} too large")
                    out.seek(p["start"])
                    out.write(content.ljust(p["size"], b"\xff"))
        candidate.chmod(0o600)
        with candidate.open("rb") as saved:
            for p in layout["partitions"]:
                saved.seek(p["start"])
                digest = hashlib.sha256(saved.read(p["size"])).hexdigest()
                expected = p["sha256"]
                if p["name"] in changes:
                    expected = hashlib.sha256(changes[p["name"]].ljust(p["size"], b"\xff")).hexdigest()
                if digest != expected:
                    raise ValueError(f"{p['name']} readback mismatch")
            saved.seek(0)
            full_hash = hashlib.file_digest(saved, "sha256").hexdigest()
        os.link(candidate, output)  # Refuse to replace an existing backup.
    print(f"{full_hash}  {output.name}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("stock_logical", "boot_fit", "root_ubi", "new_output"):
        parser.add_argument(name, type=Path)
    a = parser.parse_args()
    assemble(a.stock_logical, a.boot_fit, a.root_ubi, a.new_output)

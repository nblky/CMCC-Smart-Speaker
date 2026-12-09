"""Rehearse the cold SPL with a RAM-only download on the CMCC SL1."""
import argparse
import lzma
from pathlib import Path

import usb.util

from arm64_branch_filter import arm64_branch_filter
from run_sram_ddr_probe import bulk_transport, download_sram, wait_for_brom


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("build", type=Path)
    parser.add_argument("--port", required=True)
    parser.add_argument("--wait", type=int, default=240)
    args = parser.parse_args()
    code = (args.build / "rehearsal.bin").read_bytes()
    packed = (args.build / "stage.lzma").read_bytes()
    image = (args.build / "u-boot-cmcc-sl1.bin").read_bytes()
    if not 0 < len(code) <= 0x10000 or not 5 < len(packed) < 0x40000:
        raise ValueError("Unexpected SPL or compressed U-Boot size")
    decoded = lzma.decompress(packed[:5] + b"\xff" * 8 + packed[5:])
    if decoded != image and arm64_branch_filter(decoded, encode=False) != image:
        raise ValueError("Compressed stage does not match the selected U-Boot")

    dev = wait_for_brom(args.port, args.wait)
    try:
        for interface in dev.get_active_configuration():
            transport = bulk_transport(interface)
            if transport is None:
                continue
            usb.util.claim_interface(dev, interface.bInterfaceNumber)
            download_sram(transport, code)
            if transport.receive(4, timeout=8000) != b"DDR1":
                raise RuntimeError("Missing DDR ready acknowledgement")
            print("SPL initialized DDR. Transferring the embedded U-Boot stream.", flush=True)
            for offset in range(0, len(packed), 4096):
                transport.send(packed[offset:offset + 4096])
            if transport.receive(4, timeout=10000) != b"RX01":
                raise RuntimeError("Missing compressed stream acknowledgement")
            print("SPL received the compressed stream", flush=True)
            if transport.receive(4, timeout=30000) != b"CRC1":
                raise RuntimeError("Missing decompression and CRC acknowledgement")
            print(f"SPL verified {len(image)} bytes of decompressed U-Boot", flush=True)
            return
        raise RuntimeError("No BootROM bulk transport")
    finally:
        usb.util.dispose_resources(dev)


if __name__ == "__main__":
    main()

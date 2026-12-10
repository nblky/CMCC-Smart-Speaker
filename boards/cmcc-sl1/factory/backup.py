"""Capture and audit an SL1 NAND using its open, standard read-only service download."""
import hashlib
import json
import os
from pathlib import Path
import struct
import sys
import tempfile
import time
import zlib

from descramble import descramble_image, EXPECTED_RAW_SIZE

ASSETS = Path(__file__).resolve().parent
PAGE = 2112
PAGES = 65536


def check(ok, message):
    if not ok:
        raise ValueError(message)


def sha(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def audit(raw, logical):
    check(raw.stat().st_size == EXPECTED_RAW_SIZE, "incomplete raw NAND")
    _, _, whole = descramble_image(raw, logical, allow_partial=False)
    layout = json.loads((ASSETS / "partitions.json").read_bytes())
    by_name = {p["name"]: p for p in layout["partitions"]}
    with logical.open("rb") as f:
        offset, sector = layout["gpt_header_offset"], layout["gpt_lba_size"]
        f.seek(offset)
        header = bytearray(f.read(sector))
        check(header[:8] == b"EFI PART", "wrong NAND encoding or no stock GPT")
        size, header_crc = struct.unpack_from("<II", header, 12)
        check(92 <= size <= sector, "GPT header length")
        header[16:20] = bytes(4)
        check(zlib.crc32(header[:size]) == header_crc, "GPT header CRC")
        lba, count, stride, entries_crc = struct.unpack_from("<QIII", header, 72)
        check(1 <= count <= 256 and 128 <= stride <= 512, "GPT table geometry")
        f.seek(offset - sector + lba * sector)
        table = f.read(count * stride)
        check(len(table) == count * stride and zlib.crc32(table) == entries_crc, "GPT table CRC")
        ranges = {}
        for pos in range(0, len(table), stride):
            entry = table[pos:pos + stride]
            if not any(entry[:16]):
                continue
            name = entry[56:128].decode("utf-16-le").rstrip("\0")
            check(name not in ranges, "duplicate partition")
            first, last = struct.unpack_from("<QQ", entry, 32)
            ranges[name] = (first * sector, (last + 1) * sector)
        expected = {p["name"]: (p["start"], p["end_exclusive"])
                    for p in by_name.values() if p["source"] == "gpt"}
        check(ranges == expected, "not the SL1 NAND layout")
        parts = {}
        for p in by_name.values():
            f.seek(p["start"])
            parts[p["name"]] = hashlib.sha256(f.read(p["size"])).hexdigest()
    return {"raw": sha(raw), "logical": whole, "partitions": parts, "pages": PAGES, "bytesPerPage": PAGE}


def capture(path):
    import usb.core
    import usb.util
    try:
        import libusb_package
        backend = libusb_package.get_libusb1_backend()
    except ImportError:
        backend = None
    print("等待 SL1 BootROM。断电后按住两个音量键，通过 Micro-USB 接回并上电。", flush=True)
    end = time.monotonic() + 1800
    while time.monotonic() < end:
        devices = list(usb.core.find(find_all=True, idVendor=0x0e8d, idProduct=0x0003, backend=backend))
        check(len(devices) <= 1, "connect one SL1 at a time")
        if devices:
            break
        time.sleep(.05)
    else:
        raise TimeoutError("no SL1 BootROM within 30 minutes")
    dev = devices[0]
    try:
        config = dev.get_active_configuration()
        interfaces = []
        for interface in config:
            bulk = [e for e in interface if usb.util.endpoint_type(e.bmAttributes) == usb.util.ENDPOINT_TYPE_BULK]
            ins = [e for e in bulk if e.bEndpointAddress & 128]
            outs = [e for e in bulk if not e.bEndpointAddress & 128]
            if len(ins) == len(outs) == 1:
                interfaces.append((interface, ins[0], outs[0]))
        check(len(interfaces) == 1, "unrecognized BootROM USB interface")
        interface, ep_in, ep_out = interfaces[0]
        usb.util.claim_interface(dev, interface.bInterfaceNumber)
        pending = bytearray()

        def send(data):
            check(ep_out.write(data, timeout=2000) == len(data), "short USB write")

        def receive(size):
            while len(pending) < size:
                packet = bytes(ep_in.read(((size - len(pending) + ep_in.wMaxPacketSize - 1) // ep_in.wMaxPacketSize) * ep_in.wMaxPacketSize, timeout=12000))
                check(packet, "short USB response")
                pending.extend(packet)
            result = bytes(pending[:size])
            del pending[:size]
            return result

        def expect(data, answer=None):
            send(data)
            if answer is None:
                answer = data
            check(receive(len(answer)) == answer, "BootROM response mismatch")

        # Only the immutable NAND reader shipped with this authenticated release is accepted.
        for value in (0xa0, 0x0a, 0x50, 0x05):
            expect(bytes([value]), bytes([value ^ 255]))
        expect(b"\xfd")
        check(struct.unpack(">HH", receive(4)) == (0x8167, 0), "unsupported BootROM")
        expect(b"\xd8")
        config_word, status = struct.unpack(">IH", receive(6))
        check(status == 0 and config_word == 0xe0, "this BootROM does not match the open SL1 reference")
        reader = (ASSETS / "reader.bin").read_bytes()
        check(0 < len(reader) <= 65536, "invalid reader")
        reader += bytes(len(reader) % 2)
        for field in (b"\xd7", struct.pack(">I", 0x201000), struct.pack(">I", len(reader)), bytes(4)):
            expect(field)
        check(receive(2) == bytes(2), "reader download not authorized")
        checksum = 0
        for word, in struct.iter_unpack("<H", reader):
            checksum ^= word
        for pos in range(0, len(reader), 4096):
            send(reader[pos:pos + 4096])
        check(struct.unpack(">HH", receive(4)) == (checksum, 0), "reader download failed")
        for field in (b"\xde", struct.pack(">I", 0x201000), b"\x01"):
            expect(field)
        check(receive(2) == bytes(2), "reader rejected")
        expect(b"\x64")
        check(receive(2) == bytes(2) and receive(16)[:8] == b"MT8516OK", "reader did not start")

        def command(code, a=0, b=0, c=0):
            send(struct.pack("<4I", code, a, b, c))

        command(5)
        check(receive(16)[:4] == struct.pack("<I", 0x494e4954), "NAND initialization failed")
        command(2)
        nand_id = receive(16)
        check(nand_id[:5].hex() == "c8d1809540" and nand_id[8] & 0x41 == 0x40 and
              nand_id[12:14] == bytes(2), "wrong NAND or controller error")

        def pages(start, count):
            command(3, start, count, PAGE | 2 << 16)
            for _ in range(count):
                data = receive(PAGE)
                check(zlib.crc32(data) == struct.unpack("<I", receive(4))[0], "page transfer CRC")
                yield data

        with path.open("xb+") as out:
            for start in range(0, PAGES, 64):
                out.writelines(pages(start, 64))
                if (start + 64) % 4096 == 0:
                    print(f"{start + 64}/{PAGES} pages", flush=True)
            out.flush()
            os.fsync(out.fileno())
            for index in (0, 384, 1152, 8192, 32768, 64512, PAGES - 1):
                out.seek(index * PAGE)
                check(out.read(PAGE) == next(pages(index, 1)), "independent NAND reread mismatch")
    finally:
        usb.util.dispose_resources(dev)


def main(mode, destination):
    raw = destination / "nand-raw-2112.bin"
    logical = destination / "nand-logical.bin"
    receipt = destination / "backup.json"
    if mode == "capture":
        destination.mkdir(mode=0o700, parents=True, exist_ok=False)
        partial = destination / (raw.name + ".partial")
        capture(partial)
        os.replace(partial, raw)
        with tempfile.TemporaryDirectory(dir=destination) as temp:
            tmp_logical = Path(temp) / logical.name
            result = audit(raw, tmp_logical)
            os.replace(tmp_logical, logical)
            tmp_receipt = Path(temp) / receipt.name
            tmp_receipt.write_text(json.dumps(result, indent=2) + "\n")
            os.replace(tmp_receipt, receipt)
        print("全片备份已保存", destination)
    elif mode in ("check", "eligible"):
        saved = json.loads(receipt.read_bytes())
        with tempfile.TemporaryDirectory() as temp:
            actual = audit(raw, Path(temp) / logical.name)
        check(saved == actual and sha(logical) == actual["logical"], "backup readback mismatch")
        if mode == "eligible":
            baseline = json.loads((ASSETS / "partitions.json").read_bytes())
            for part in baseline["partitions"]:
                if part["name"] in ("UBOOT", "MISC", "BOOTIMG1", "ROOTFS1", "BOOTIMG2", "ROOTFS2"):
                    check(part["sha256"] == saved["partitions"][part["name"]], "unsupported stock " + part["name"])
        print(saved["partitions"]["NVRAM"])
    else:
        raise ValueError("invalid backup operation")


if __name__ == "__main__":
    try:
        main(sys.argv[1], Path(sys.argv[2]))
    except Exception as error:
        sys.exit(str(error))

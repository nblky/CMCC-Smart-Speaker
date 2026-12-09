"""Run the CMCC_SL1 SRAM DDR probe through the stock BootROM USB interface."""

import argparse
from pathlib import Path
import struct
import sys
import time
import zlib

import usb.core
import usb.util


PROBE = Path(__file__).resolve().parents[1] / "output" / "spl-ddr-test" / "ddr-sram-probe.bin"
UBOOT_STAGE = PROBE.parents[1] / "uboot-stage-7.3" / "u-boot-cmcc-sl1.bin"
SRAM_ENTRY = 0x201000


def brom_device(location):
    for device in usb.core.find(find_all=True, idVendor=0x0e8d, idProduct=0x0003):
        actual = f"{device.bus}-" + ".".join(str(port) for port in device.port_numbers or ())
        if actual == location:
            return device
    return None


def wait_for_brom(location, seconds):
    previous = brom_device(location)
    previous_address = previous.address if previous is not None else None
    deadline = time.monotonic() + seconds
    print(f"Waiting for a fresh BootROM connection on USB port {location}", flush=True)
    while time.monotonic() < deadline:
        device = brom_device(location)
        if device is None:
            previous_address = None
        elif device.address != previous_address:
            return device
        time.sleep(0.05)
    raise RuntimeError(f"No fresh BootROM connection appeared on USB port {location}")


class Transport:
    def __init__(self, incoming, outgoing):
        self.incoming = incoming
        self.outgoing = outgoing
        self.pending = bytearray()

    def send(self, data):
        if self.outgoing.write(data, timeout=1500) != len(data):
            raise RuntimeError("Short USB write")

    def receive(self, length, timeout=1500):
        while len(self.pending) < length:
            packet = self.incoming.read(self.incoming.wMaxPacketSize, timeout=timeout)
            if not len(packet):
                raise RuntimeError("Empty BootROM response")
            self.pending.extend(packet)
        data = bytes(self.pending[:length])
        del self.pending[:length]
        return data

    def echo(self, data):
        self.send(data)
        if self.receive(len(data)) != data:
            raise RuntimeError("BootROM command echo did not match")

    def status(self, operation):
        (status,) = struct.unpack(">H", self.receive(2))
        if status >= 0x1000:
            raise RuntimeError(f"{operation} returned {status:#06x}")

    def reply(self, expected_phase):
        magic, phase, status, detail = struct.unpack("<4I", self.receive(16, timeout=5000))
        if magic == 0x33524444 and phase == 1 and expected_phase == 2:
            reasons = {
                1: "unexpected timer frequency",
                2: "DDR was already initialized",
                3: "timer did not advance",
            }
            reason = reasons.get(status, f"unknown precheck status {status}")
            raise RuntimeError(f"DDR precheck failed ({reason}), detail {detail:#x}")
        if magic != 0x33524444 or phase != expected_phase:
            raise RuntimeError(f"Unexpected probe response {magic:#010x}, phase {phase}, status {status}, detail {detail:#x}")
        return status, detail


def receive_memory_test(transport):
    status, offset = transport.reply(3)
    if status == 1:
        raise RuntimeError(f"DDR test rejected the current range or CPU mode, detail {offset:#x}")
    expected, observed = transport.reply(6)
    if status:
        return (f"DDR test failed with status {status} at offset {offset:#x}, "
                f"wrote {expected:#010x}, read {observed:#010x}")
    return None


def compare_memory(transport):
    transport.send(b"COMP")
    stages = (
        "initial configuration",
        "stock DQS gating",
        "stock DQS gating and PHY delays",
        "stock timings and output drive",
        "stock timings, output drive and CONF1 bit 1",
    )
    for index, label in enumerate(stages):
        stage, detail = transport.reply(9)
        if stage != index:
            raise RuntimeError(f"Unexpected DDR comparison stage {stage}")
        print(f"DDR comparison {label}, register readback {detail:#010x}", flush=True)
        first, second = transport.reply(7)
        halfwords, combined = transport.reply(8)
        print(f"  32-bit writes 0xa5c369f0 0x6e5a870d -> {first:#010x} {second:#010x}", flush=True)
        print(f"  16-bit writes 0x1357 0x9bdf -> separate {halfwords:#010x}, combined {combined:#010x}", flush=True)
        failure = receive_memory_test(transport)
        if failure is None:
            status, completed = transport.reply(10)
            if status != 0 or completed != index:
                raise RuntimeError(f"Unexpected DDR comparison result {status}, stage {completed}")
            print(f"DDR_TEST_OK 512 KiB after {label}", flush=True)
            return
        print(failure, flush=True)
    status, completed = transport.reply(10)
    if status != 1 or completed != len(stages) - 1:
        raise RuntimeError(f"Unexpected DDR comparison result {status}, stage {completed}")
    raise RuntimeError("DDR comparison completed with memory errors in all stages")


def verify_tx_lanes(transport, expected):
    lane0, lane1 = transport.reply(32)
    actual = tuple(reg & 0x003f3f00 for reg in (lane0, lane1))
    if actual != tuple((tap << 16) | (tap << 8) for tap in expected):
        raise RuntimeError(f"TX taps {expected} register mismatch: {lane0:#010x}/{lane1:#010x}")
    print(f"TX lane registers: {lane0:#010x}/{lane1:#010x}", flush=True)
    if not receive_pte_suite(transport):
        raise RuntimeError(f"TX taps {expected} failed the 3 MiB PTE check")
    print("DDR_PTE_WIDTH_OK", flush=True)


def verify_tx8(transport):
    verify_tx_lanes(transport, (8, 8))


def receive_pte_suite(transport):
    failed = False
    for base in (0x47c00000, 0x46d00000, 0x40800000):
        for write_width in (32, 64):
            result_width, result_base = transport.reply(20)
            if result_width == 2:
                raise RuntimeError("PTE pattern delay timed out")
            if (result_width, result_base) != (write_width, base):
                raise RuntimeError(f"Unexpected PTE write result {result_width}, base {result_base:#x}")
            for read_width in (32, 64):
                result_width, errors = transport.reply(21)
                low, high = transport.reply(18)
                mask = high << 32 | low
                if result_width != read_width or errors > 1048576 or bool(mask) != bool(errors):
                    raise RuntimeError(f"Invalid PTE width result {result_width}, errors {errors}")
                failed |= bool(errors)
                detail = ""
                if errors:
                    first_pass, offset = transport.reply(22)
                    low, high = transport.reply(23)
                    expected = high << 32 | low
                    low, high = transport.reply(24)
                    observed = high << 32 | low
                    first_mask = expected ^ observed
                    if first_pass >= 8 or offset >= 0x100000 or offset % 8 or not first_mask or first_mask & ~mask:
                        raise RuntimeError("Invalid first PTE failure")
                    detail = f", first pass {first_pass} offset {offset:#x}, {expected:#018x} -> {observed:#018x}"
                print(f"  {base:#010x} write{write_width}/read{read_width}: "
                      f"bad words={errors}/1048576, XOR={mask:#018x}{detail}", flush=True)
    return not failed


def send_uboot(transport, uboot, tx8_check=False):
    if tx8_check:
        verify_tx8(transport)
    status, detail = transport.reply(11)
    if status or detail != 0x8516:
        raise RuntimeError(f"DDR instruction execution test returned {detail:#x}")
    print("DDR_EXEC_OK at 0x40080000", flush=True)

    crc = zlib.crc32(uboot)
    transport.send(struct.pack("<II", len(uboot), crc))
    for offset in range(0, len(uboot), 4096):
        transport.send(uboot[offset:offset + 4096])
    status, detail = transport.reply(12)
    if status or detail != crc:
        raise RuntimeError(f"U-Boot DDR readback failed with status {status}, result {detail:#010x}")
    print(f"U-Boot DDR readback CRC32 verified ({len(uboot)} bytes, {crc:#010x})", flush=True)


def bulk_transport(interface):
    endpoints = [
        endpoint for endpoint in interface
        if usb.util.endpoint_type(endpoint.bmAttributes) == usb.util.ENDPOINT_TYPE_BULK
    ]
    incoming = next((ep for ep in endpoints if ep.bEndpointAddress & 0x80), None)
    outgoing = next((ep for ep in endpoints if not ep.bEndpointAddress & 0x80), None)
    if incoming is not None and outgoing is not None:
        return Transport(incoming, outgoing)
    return None


def fastboot_reply(transport, expected):
    response = bytes(transport.incoming.read(64, timeout=3000))
    if response != expected:
        raise RuntimeError(f"Fastboot returned {response!r}, expected {expected!r}")


def read_fit_boot_log(transport):
    while True:
        transport.send(b"oem board:boot-log")
        response = bytes(transport.incoming.read(64, timeout=3000))
        if response == b"OKAY":
            return
        if not response.startswith(b"OKAY "):
            raise RuntimeError(f"Could not read U-Boot boot log: {response!r}")
        print("U-Boot | " + response[5:].decode("ascii", errors="replace"), flush=True)


def boot_linux(location, fit, fit_diagnostics=False, fit_staged=False, fit_attempts=1,
               check_nand=False, from_nand=False):
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        devices = usb.core.find(find_all=True, idVendor=0x0e8d, idProduct=0x201c)
        for device in devices:
            actual = f"{device.bus}-" + ".".join(str(port) for port in device.port_numbers or ())
            if actual != location:
                continue
            try:
                for interface in device.get_active_configuration():
                    if (interface.bInterfaceClass, interface.bInterfaceSubClass,
                            interface.bInterfaceProtocol) != (0xff, 0x42, 0x03):
                        continue
                    transport = bulk_transport(interface)
                    if transport is None:
                        continue
                    usb.util.claim_interface(device, interface.bInterfaceNumber)
                    transport.send(b"getvar:product")
                    fastboot_reply(transport, b"OKAYCMCC_SL1_UBOOT_RAM")
                    print("UBOOT_RAM_FASTBOOT_OK", flush=True)

                    if check_nand:
                        transport.send(b"oem board:check-bootimg1")
                        response = bytes(transport.incoming.read(64, timeout=18000))
                        print(f"U-Boot NAND check {response!r}", flush=True)
                        read_fit_boot_log(transport)

                    if from_nand:
                        prepare = b"oem board:prepare-bootimg2"
                    else:
                        length = f"{len(fit):08x}".encode("ascii")
                        prepare = b"oem board:prepare-staged-linux=" + length
                        if not fit_staged:
                            prepare = b"oem board:prepare-linux"
                            transport.send(b"download:" + length)
                            fastboot_reply(transport, b"DATA" + length)
                            for offset in range(0, len(fit), 4096):
                                transport.send(fit[offset:offset + 4096])
                            fastboot_reply(transport, b"OKAY")
                            print(f"LINUX_FIT_DOWNLOAD_OK {len(fit)} bytes", flush=True)
                        if fit_diagnostics:
                            print(f"Host FIT CRC32 {zlib.crc32(fit):08x}", flush=True)
                    for attempt in range(1, fit_attempts + 1):
                        transport.send(prepare)
                        response = bytes(transport.incoming.read(64, timeout=18000 if from_nand else 10000))
                        if fit_diagnostics or from_nand:
                            print(f"U-Boot prepare-linux attempt {attempt}: {response!r}", flush=True)
                            read_fit_boot_log(transport)
                        if response == b"OKAYLINUX_PREPARED":
                            break
                        if response != b"FAILFIT or DTB load failed" or attempt == fit_attempts:
                            raise RuntimeError(f"Linux preparation failed: {response!r}")
                    print("LINUX_PREPARED_OK", flush=True)
                    transport.send(b"boot")
                    fastboot_reply(transport, b"OKAY")
                    print("LINUX_BOOT_COMMAND_OK", flush=True)
                    return
            finally:
                usb.util.dispose_resources(device)
        time.sleep(0.05)
    raise RuntimeError("RAM U-Boot Fastboot was not detected on the selected USB port")


def scan_read_latency(transport):
    transport.send(b"RLAT")
    seen = set()
    clean = []
    original = None
    while True:
        tap, reg = transport.reply(16)
        if tap == 34:
            raise RuntimeError("DATLAT timing update timed out")
        if original is None:
            if tap != 32:
                raise RuntimeError("Missing DATLAT baseline")
            original = reg
            label = "baseline"
        elif tap == 33:
            if seen != set(range(5, 32)) or reg != original:
                raise RuntimeError("Incomplete DATLAT scan or failed register restore")
            label = "restored"
        else:
            if tap not in range(5, 32) or tap in seen:
                raise RuntimeError(f"Unexpected DATLAT tap {tap}")
            delay = tap - 4
            fields = tap | (delay << 8) | (delay << 26)
            if (reg & 0x7c001f1f) != fields:
                raise RuntimeError(f"Incorrect DATLAT register at tap {tap}: {reg:#010x}")
            seen.add(tap)
            label = f"tap {tap}"
        first, second = transport.reply(17)
        low, high = transport.reply(18)
        mask = high << 32 | low
        if max(first, second) > 8192 or bool(first or second) != bool(mask):
            raise RuntimeError("Invalid DATLAT error counters")
        print(f"DATLAT {label}, reg={reg:#010x}, bad words={first}/{second}, XOR mask={mask:#018x}",
              flush=True)
        if tap == 33:
            break
        if tap < 32 and mask == 0:
            clean.append(tap)
    print(f"Zero-error taps in both scratch regions: {sorted(clean)}", flush=True)
    if not clean:
        raise RuntimeError("No zero-error DATLAT tap on this read scan")


def compare_pte_width(transport):
    transport.send(b"WDTH")
    original = None
    for timing in ("baseline", "center"):
        status, reg = transport.reply(19)
        if status:
            raise RuntimeError(f"DATLAT update failed, register {reg:#010x}")
        if timing == "baseline":
            original = reg
        elif reg & 31 != 20:
            raise RuntimeError(f"Wrong DATLAT at center, register {reg:#010x}")
        print(f"PTE {timing}: DATLAT={reg & 31}, reg={reg:#010x}", flush=True)
        for base in (0x47c00000, 0x46d00000, 0x40800000):
            for write_width in (32, 64):
                result_width, result_base = transport.reply(20)
                if result_width == 2:
                    raise RuntimeError("PTE pattern delay timed out")
                if (result_width, result_base) != (write_width, base):
                    raise RuntimeError(f"Unexpected PTE write result {result_width}, base {result_base:#x}")
                for read_width in (32, 64):
                    result_width, errors = transport.reply(21)
                    low, high = transport.reply(18)
                    mask = high << 32 | low
                    if result_width != read_width or errors > 1048576 or bool(mask) != bool(errors):
                        raise RuntimeError(f"Invalid PTE width result {result_width}, errors {errors}")
                    detail = ""
                    if errors:
                        first_pass, offset = transport.reply(22)
                        low, high = transport.reply(23)
                        expected = high << 32 | low
                        low, high = transport.reply(24)
                        observed = high << 32 | low
                        first_mask = expected ^ observed
                        if first_pass >= 8 or offset >= 0x100000 or offset % 8 or not first_mask or first_mask & ~mask:
                            raise RuntimeError("Invalid first PTE failure")
                        detail = f", first pass {first_pass} offset {offset:#x}, {expected:#018x} -> {observed:#018x}"
                    print(f"  {base:#010x} write{write_width}/read{read_width}: "
                          f"bad words={errors}/1048576, XOR={mask:#018x}{detail}", flush=True)
    status, reg = transport.reply(25)
    if status or reg != original:
        raise RuntimeError(f"DATLAT restore failed, register {reg:#010x}")
    print(f"PTE comparison complete, DATLAT restored to {reg & 31}", flush=True)


def scan_tx_phase(transport):
    transport.send(b"TXPH")
    lane0, lane1 = transport.reply(29)
    print(f"TX initial lane registers: {lane0:#010x}/{lane1:#010x}", flush=True)
    clean = []
    for tap in (64, *range(64), 65):
        index, first = transport.reply(26)
        if index == 66:
            reason = {1: "update readback mismatch", 2: "restore readback mismatch"}.get(first, first)
            raise RuntimeError(f"TX phase scan stopped: {reason}")
        second, low = transport.reply(27)
        high, reserved = transport.reply(28)
        mask = high << 32 | low
        if index != tap or reserved or max(first, second) > 32768 or bool(mask) != bool(first or second):
            raise RuntimeError(f"Invalid TX phase result at tap {tap}")
        label = "baseline" if tap == 64 else "restored" if tap == 65 else f"tap {tap}"
        print(f"TX {label}, bad words={first}/{second}, XOR={mask:#018x}", flush=True)
        if tap < 64 and not mask:
            clean.append(tap)
    if transport.reply(30) != (0, 0):
        raise RuntimeError("TX phase registers did not restore")
    print(f"Zero-error TX taps in both scratch regions: {clean}", flush=True)


def test_lane_pair(transport, pair, latency, timer_mhz, full=False, data_screen=False):
    lane0, lane1 = pair
    transport.send(bytes((lane0, lane1, latency, 2 if data_screen else int(full))))
    label, first = transport.reply(26)
    second, low = transport.reply(27)
    high, reserved = transport.reply(28)
    mask = high << 32 | low
    if (label != (lane0 | lane1 << 8 | latency << 16) or reserved or
            max(first, second) > 32768 or bool(mask) != bool(first or second)):
        raise RuntimeError("Invalid DDR lane sample")
    print(f"sample {lane0}/{lane1} DATLAT={latency} errors={first}/{second} xor={mask:#018x}")
    passed = not mask
    if data_screen:
        failure = receive_memory_test(transport)
        print(f"  screen 64 KiB: {failure or 'PASS'}")
        passed &= failure is None
    if full:
        for size in ("512 KiB", "8 MiB"):
            failure = receive_memory_test(transport)
            print(f"  address/data {size}: {failure or 'PASS'}")
            passed &= failure is None
        passed &= receive_pte_suite(transport)
        for trial in range(3):
            errors, ticks = transport.reply(36)
            if not ticks:
                raise RuntimeError("DDR benchmark timer stopped")
            mib_per_s = 16 * timer_mhz * 1_000_000 / ticks
            print(f"  stream{trial}: ticks={ticks} errors={errors} aggregate={mib_per_s:.2f} MiB/s")
            passed &= not errors
        print(f"FULL {lane0}/{lane1} DATLAT={latency} {'PASS' if passed else 'FAIL'}", flush=True)
    return passed


def train_tx_lanes(transport, mode):
    transport.send(b"LANE")
    fields, timer_mhz = transport.reply(35)
    latency = fields & 31
    if timer_mhz not in (13, 26):
        raise RuntimeError(f"Unexpected timer scale {timer_mhz}")
    print(f"Initial DATLAT={latency}, workload timer {timer_mhz} MHz", flush=True)
    if mode == "stock-window":
        # One factory boot read back 48/46, another 44/46.
        anchors = [(48, 46), (44, 46), (6, 12), (8, 8)]
        for pair in anchors[:2]:
            test_lane_pair(transport, pair, latency, timer_mhz, full=True)
        coarse = [(a, b) for a in range(0, 64, 4) for b in range(0, 64, 4)]
        clean = [pair for pair in dict.fromkeys(anchors + coarse)
                 if test_lane_pair(transport, pair, latency, timer_mhz, data_screen=True)]
        print(f"Passed both short screens: {clean}", flush=True)
        if clean:
            center_a, center_b = min(clean, key=lambda p: abs(p[0]-48) + abs(p[1]-46))
            for a in range(max(0, center_a-3), min(64, center_a+4)):
                for b in range(max(0, center_b-3), min(64, center_b+4)):
                    if (a,b) not in clean and test_lane_pair(transport, (a,b), latency, timer_mhz, data_screen=True):
                        clean.append((a,b))
            def neighbours(pair):
                a, b = pair
                return sum((a+x,b+y) in clean for x in range(-2,3) for y in range(-2,3))
            for pair in sorted(clean, key=neighbours, reverse=True)[:4]:
                test_lane_pair(transport, pair, latency, timer_mhz, full=True)
    elif mode == "baseline":
        test_lane_pair(transport, (8, 8), latency, timer_mhz, full=True)
    else:
        # Scan both directions; lane order can differ from the CPU's byte order.
        grid = {(a, b) for a in range(2, 12) for b in range(4, 22)}
        grid |= {(b, a) for a, b in grid}
        clean = {pair for pair in sorted(grid)
                 if test_lane_pair(transport, pair, latency, timer_mhz)}
        print(f"Short tests passed: {len(clean)}/{len(grid)}", flush=True)
        if clean:
            # Rank by the nearest tested failing point or untested boundary.
            def margin(pair):
                a, b = pair
                radius = 1
                while all((x, y) in clean for x in range(a-radius, a+radius+1)
                          for y in range(b-radius, b+radius+1)):
                    radius += 1
                return radius

            ranked = sorted(clean, key=lambda pair: (-margin(pair), abs(pair[0]-6)+abs(pair[1]-12)))
            candidates = [ranked[0]]
            for pair in ranked:
                if len(candidates) >= 4:
                    break
                if all(max(abs(pair[0]-a), abs(pair[1]-b)) >= 2 for a, b in candidates):
                    candidates.append(pair)
            candidates += [pair for pair in ((5, 5), (6, 6), (8, 8))
                           if pair in clean and pair not in candidates]
        else:
            candidates = []
        successes = [pair for pair in candidates
                     if test_lane_pair(transport, pair, latency, timer_mhz, full=True)]
        print(f"Qualified in this session at DATLAT {latency}: {successes}", flush=True)
        if not successes:
            # Revisit the near-edge samples at alternate receive latencies.
            subset = [(a, b) for a in (4, 6, 8, 10, 12, 15) for b in (5, 8, 12, 15)]
            for alternate in (latency-2, latency-1, latency+1, latency+2, 20):
                if not 5 <= alternate <= 31 or alternate == latency:
                    continue
                clean = [pair for pair in subset
                         if test_lane_pair(transport, pair, alternate, timer_mhz)]
                for pair in clean[:3]:
                    if test_lane_pair(transport, pair, alternate, timer_mhz, full=True):
                        successes.append(pair)
                if successes:
                    print(f"Qualified in this session at DATLAT {alternate}: {successes}", flush=True)
                    break
    transport.send(bytes([255]) * 4)
    if transport.reply(30) != (0, 0):
        raise RuntimeError("DDR lane/latency registers did not restore")
    print("DDR registers restored; probe requests reset.", flush=True)


def download_sram(transport, payload):
    for challenge in (0xa0, 0x0a, 0x50, 0x05):
        transport.send(bytes([challenge]))
        if transport.receive(1) != bytes([challenge ^ 0xff]):
            raise RuntimeError("BootROM handshake did not match")
    transport.echo(b"\xfd")
    hwcode, status = struct.unpack(">HH", transport.receive(4))
    if hwcode != 0x8167 or status != 0:
        raise RuntimeError(f"Unexpected BootROM chip identifier {hwcode:#x} or status {status:#x}")
    transport.echo(b"\xd8")
    config, status = struct.unpack(">IH", transport.receive(6))
    if status != 0 or config & 7:
        raise RuntimeError(f"Stock BootROM SRAM download unavailable for config {config:#x}, status {status:#x}")
    print(f"BootROM ready, chip {hwcode:#x}, config {config:#x}", flush=True)

    address = struct.pack(">I", SRAM_ENTRY)
    if len(payload) % 2:
        payload += b"\x00"
    for field in (b"\xd7", address, struct.pack(">I", len(payload)), bytes(4)):
        transport.echo(field)
    transport.status("SRAM download header")
    checksum = 0
    for (word,) in struct.iter_unpack("<H", payload):
        checksum ^= word
    for offset in range(0, len(payload), 4096):
        transport.send(payload[offset:offset + 4096])
    received_checksum, status = struct.unpack(">HH", transport.receive(4))
    if received_checksum != checksum or status >= 0x1000:
        raise RuntimeError("BootROM rejected the SRAM probe transfer")

    for field in (b"\xde", address, b"\x01"):
        transport.echo(field)
    transport.status("AArch64 SRAM entry")
    transport.echo(b"\x64")
    transport.status("AArch64 execution")


def run_probe(transport, payload, compare=False, extended=False, uboot=None, staged_fit=None,
              test_uboot_ddr=False, read_latency=False, pte_width=False, tx_phase=False,
              tx8_check=False, lane_mode=None, tx1600_check=False):
    download_sram(transport, payload)
    status, detail = transport.reply(0)
    if status != 0:
        raise RuntimeError(f"SRAM probe failed its initial check at {detail:#x}")
    print("SRAM probe is running", flush=True)
    transport.send(b"COLD")
    status, detail = transport.reply(2)
    if status != 0:
        raise RuntimeError(f"DDR initialization timed out at operation {detail}")
    print(f"DDR initialization returned DDRCONF0={detail:#010x}", flush=True)
    pll_count, emi_cona = transport.reply(4)
    dramc_conf1, phy_d94 = transport.reply(5)
    print(f"PLL count={pll_count}, EMI_CONA={emi_cona:#010x}, "
          f"DRAMC_CONF1={dramc_conf1:#010x}, PHY+0xd94={phy_d94:#010x}", flush=True)
    if lane_mode:
        train_tx_lanes(transport, lane_mode)
        return
    if tx_phase:
        scan_tx_phase(transport)
        return
    if pte_width:
        compare_pte_width(transport)
        return
    if read_latency:
        scan_read_latency(transport)
        return
    if compare:
        compare_memory(transport)
        return
    if test_uboot_ddr:
        transport.send(b"HIGH")
        for address, size in ((0x47800000, "4 MiB"), (0x47C00000, "1 MiB")):
            failure = receive_memory_test(transport)
            if failure:
                raise RuntimeError(f"{address:#010x} {size}: {failure}")
            print(f"DDR_TEST_OK {address:#010x} {size}", flush=True)
        return

    command = b"BOOT" if uboot is not None else (b"WIDE" if extended else b"TEST")
    if staged_fit is not None:
        command = b"UFIT"
    transport.send(command)
    failure = receive_memory_test(transport)
    if failure:
        raise RuntimeError(failure)
    print("DDR_TEST_OK 512 KiB", flush=True)
    if command != b"TEST":
        failure = receive_memory_test(transport)
        if failure:
            raise RuntimeError(f"8 MiB: {failure}")
        print("DDR_TEST_OK 8 MiB", flush=True)
    if uboot is not None:
        if tx1600_check:
            verify_tx_lanes(transport, (48, 46))
        send_uboot(transport, uboot, tx8_check)
    if staged_fit is not None:
        crc = zlib.crc32(staged_fit)
        transport.send(struct.pack("<II", len(staged_fit), crc))
        for offset in range(0, len(staged_fit), 4096):
            transport.send(staged_fit[offset:offset + 4096])
        status, detail = transport.reply(13)
        if status or detail != crc:
            raise RuntimeError(f"SRAM FIT staging returned status {status}, result {detail:#010x}")
        print(f"SRAM FIT DDR readback CRC32 verified ({len(staged_fit)} bytes, {crc:#010x})", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", required=True, help="USB physical port, for example 2-1.2")
    parser.add_argument("--wait", type=float, default=25, help="seconds to wait for the cold BootROM appearance")
    parser.add_argument("--probe", type=Path, default=PROBE, help="compiled CMCC_SL1 SRAM probe")
    parser.add_argument("--uboot", type=Path, default=UBOOT_STAGE, help="compiled CMCC_SL1 RAM U-Boot binary")
    parser.add_argument("--fit-diagnostics", action="store_true", help="collect boot logs from a diagnostic RAM U-Boot build")
    parser.add_argument("--stage-fit", action="store_true", help="load the FIT with the SRAM probe before launching U-Boot")
    parser.add_argument("--fit-attempts", type=int, choices=range(1, 5), default=1,
                        help="try loading the same staged FIT again if U-Boot rejects it")
    parser.add_argument("--check-nand", action="store_true",
                        help="read and hash stock BOOTIMG1 before booting Linux")
    tx_group = parser.add_mutually_exclusive_group()
    tx_group.add_argument("--verify-ddr1600", action="store_true", help="verify the SL1 DDR3-1600 48/46 lane settings and PTE checks")
    tx_group.add_argument("--verify-tx8", action="store_true",
                        help="expect the TX 8 probe's live DDR readback and pattern checks")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--compare", action="store_true", help="compare this board's stock DDR settings")
    mode.add_argument("--scan-read-latency", action="store_true", help="measure DATLAT in two scratch buffers")
    mode.add_argument("--compare-pte-width", action="store_true", help="compare 32-bit and 64-bit PTE pattern accesses")
    mode.add_argument("--train-tx-lanes", choices=("screen", "baseline", "stock-window"),
                      help="screen independent lane taps and stress-test candidates in SRAM")
    mode.add_argument("--scan-tx-phase", action="store_true", help="scan rank 0 TX fine phase with PTE patterns")
    mode.add_argument("--extended", action="store_true", help="test another 8 MiB if the 512 KiB test passes")
    mode.add_argument("--test-uboot-ddr", action="store_true", help="test the DDR used by the relocated U-Boot")
    mode.add_argument("--boot-uboot", action="store_true", help="start the local CMCC_SL1 RAM U-Boot build")
    mode.add_argument("--boot-linux", type=Path, metavar="FIT", help="boot a Linux FIT through CMCC_SL1 RAM U-Boot")
    mode.add_argument("--boot-from-nand", action="store_true",
                      help="boot the FIT in BOOTIMG2 through the NAND-capable RAM U-Boot")
    args = parser.parse_args()
    starts_linux = args.boot_linux is not None or args.boot_from_nand
    if (args.fit_diagnostics or args.check_nand) and not starts_linux:
        parser.error("--fit-diagnostics and --check-nand require a Linux boot mode")
    if (args.verify_tx8 or args.verify_ddr1600) and not (starts_linux or args.boot_uboot):
        parser.error("TX verification requires a U-Boot handoff")
    if args.stage_fit and args.boot_linux is None:
        parser.error("--stage-fit requires --boot-linux")
    if args.fit_attempts > 1 and not args.stage_fit:
        parser.error("multiple FIT attempts require --stage-fit")
    payload = args.probe.read_bytes()
    if not payload or len(payload) > 0x10000:
        raise RuntimeError("The expected SRAM DDR probe is missing or oversized")
    uboot = None
    if args.boot_uboot or starts_linux:
        uboot = args.uboot.read_bytes()
        if not 0x60 <= len(uboot) <= 0x80000 or uboot[0x38:0x3c] != b"ARM\x64":
            raise RuntimeError("The CMCC_SL1 U-Boot binary has an invalid size or ARM64 header")
        if struct.unpack_from("<Q", uboot, 0x40)[0] != 0x40080000:
            raise RuntimeError("The CMCC_SL1 U-Boot binary uses the wrong link address")
    fit = None
    if args.boot_linux is not None:
        fit = args.boot_linux.read_bytes()
        if len(fit) < 40 or len(fit) > 0x1000000 or fit[:4] != b"\xd0\x0d\xfe\xed":
            raise RuntimeError("The Linux FIT is invalid or exceeds the RAM Fastboot buffer")
        if args.stage_fit and len(fit) > 0x800000:
            raise RuntimeError("The Linux FIT exceeds the SRAM probe's 8 MiB staging buffer")
    device = wait_for_brom(args.port, args.wait)
    try:
        configuration = device.get_active_configuration()
        for interface in configuration:
            transport = bulk_transport(interface)
            if transport is None:
                continue
            usb.util.claim_interface(device, interface.bInterfaceNumber)
            run_probe(transport, payload, args.compare, args.extended, uboot,
                      staged_fit=fit if args.stage_fit else None, test_uboot_ddr=args.test_uboot_ddr,
                      read_latency=args.scan_read_latency, pte_width=args.compare_pte_width,
                      tx_phase=args.scan_tx_phase, tx8_check=args.verify_tx8, lane_mode=args.train_tx_lanes, tx1600_check=args.verify_ddr1600)
            break
        else:
            raise RuntimeError("BootROM bulk endpoint pair unavailable")
    finally:
        usb.util.dispose_resources(device)
    if starts_linux:
        boot_linux(args.port, fit, args.fit_diagnostics, args.stage_fit, args.fit_attempts,
                   check_nand=args.check_nand, from_nand=args.boot_from_nand)


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, usb.core.USBError) as error:
        sys.exit(str(error))

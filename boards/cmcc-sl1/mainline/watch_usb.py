"""Observe the CMCC SL1 boot probe on its USB CDC ACM port (requires pyserial)."""
import argparse
import time

import serial
from serial.tools import list_ports


def observe(seconds):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        for port in list_ports.comports():
            if (port.vid, port.pid, port.serial_number) != (0x1D6B, 0x0104, "CMCC-SL1-USB1"):
                continue
            try:
                with serial.Serial(port.device, timeout=1) as tty:
                    while time.monotonic() < deadline:
                        line = tty.read_until(b"\n", 512).strip()
                        if line == b"CMCC_SL1_INIT_OK kernel=6.12.30-cmcc-sl1-usb1 board=CMCC SL1 pid=1":
                            print(port.device, line.decode())
                            return True
            except (serial.SerialException, OSError):
                continue
        time.sleep(0.2)
    print("No matching USB boot report within the observation period.")
    return False


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--seconds", type=float, default=90)
    raise SystemExit(0 if observe(parser.parse_args().seconds) else 1)

"""Capture the CMCC SL1 USB log on the Mac. Output is the raw kernel stream."""
import argparse
import sys
import time

import serial
from serial.tools import list_ports


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--seconds", type=int, default=120)
    args = parser.parse_args()
    deadline = time.monotonic() + args.seconds
    received = False
    while time.monotonic() < deadline:
        for port in list_ports.comports():
            if (port.vid, port.pid, port.serial_number) != (0x0525, 0xA4A7, "CMCC-SL1-USBLOG"):
                continue
            try:
                with serial.Serial(port.device, baudrate=115200, timeout=0.25) as tty:
                    print(f"Listening on {port.device}", file=sys.stderr)
                    while time.monotonic() < deadline:
                        data = tty.read(tty.in_waiting or 1)
                        if data:
                            sys.stdout.buffer.write(data)
                            sys.stdout.buffer.flush()
                            received = True
            except (serial.SerialException, OSError) as err:
                print(f"USB port: {err}", file=sys.stderr)
        time.sleep(0.15)
    if not received:
        print("No log bytes received in this window.", file=sys.stderr)
    return 0 if received else 1


if __name__ == "__main__":
    raise SystemExit(main())

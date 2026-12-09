"""Observe the FIT kernel through a simulated USB host with the board's init as PID 1."""
import argparse
import importlib.util
from pathlib import Path
import subprocess
import tempfile

import pexpect


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="Directory produced by build.sh")
    out = parser.parse_args().output.resolve()
    here = Path(__file__).resolve().parent
    spec = importlib.util.spec_from_file_location("fit_verify", here.parent / "verify-boot.py")
    verify = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(verify)
    with tempfile.TemporaryDirectory() as temp:
        tmp = Path(temp)
        kernel = verify.fit_payloads(out / "BOOTIMG1-usb-log.itb", tmp)
        if kernel.read_bytes() != (out / "Image").read_bytes():
            raise ValueError("FIT contains an unexpected kernel")
        args = subprocess.check_output(
            ["fdtget", tmp / "board.dtb", "/chosen", "bootargs"], text=True
        ).strip().split()
        args[args.index("rdinit=/init")] = "rdinit=/observe"
        subprocess.run([
            "docker", "run", "--rm", "--network", "none", "-v", f"{tmp}:/out",
            "-v", f"{here}/read-acm.c:/read-acm.c:ro", "cmcc-sl1-kbuild:bookworm",
            "gcc", "-Wall", "-Wextra", "-Os", "-static", "-s", "/read-acm.c",
            "-o", "/out/read-acm"], check=True)
        subprocess.run([
            "docker", "run", "--rm", "--network", "none",
            "-v", f"{out}/dummy_hcd.ko:/dummy_hcd.ko:ro",
            "-v", f"{here}/observe-qemu:/observer:ro", "-v", f"{tmp}:/out",
            "cmcc-sl1-ubi:3.22", "sh", "-ec", """
                mkdir -p /stage/lib /stage/bin
                cd /stage
                cp /bin/busybox bin/
                cp /lib/ld-musl-aarch64.so.1 lib/
                ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
                cp /observer observe && chmod 755 observe
                cp /dummy_hcd.ko /out/read-acm .
                find . | cpio -o -H newc > /out/observer.cpio
            """], check=True)
        qemu = ["-M", "virt", "-cpu", "cortex-a53", "-m", "128M", "-nographic",
                "-monitor", "none", "-nic", "none", "-no-reboot", "-kernel", str(kernel),
                "-initrd", str(tmp / "observer.cpio"), "-append", " ".join(args)]
        guest = pexpect.spawn("qemu-system-aarch64", qemu, encoding="utf-8",
                              codec_errors="replace", timeout=30)
        try:
            with (out / "qemu-usb.log").open("w") as log:
                guest.logfile_read = log
                guest.expect(r"USB-RX [^\r\n]*Linux version 6\.12\.30-cmcc-sl1-usblog")
                for _ in range(2):
                    guest.expect(r"USB-RX [^\r\n]*CMCC_SL1_USB_LOG pid=1 tick=[0-9]+")
        finally:
            guest.close(force=True)
    print("Received the FIT kernel banner and two PID 1 reports on simulated ttyACM0.")


if __name__ == "__main__":
    main()

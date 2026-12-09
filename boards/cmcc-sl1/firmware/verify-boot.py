"""Boot a shipped FIT payload or a UBI on simulated NAND and verify an authenticated console."""
import argparse
import hashlib
from pathlib import Path
import struct
import subprocess
import tempfile

import pexpect


def fit_payloads(fit, tmp):
    # dumpimage returns the stored bytes. Verify against both hashes in the actual FIT.
    for index, node, name in [(0, "kernel-1", "Image.lz4"), (1, "fdt-1", "board.dtb")]:
        out = tmp / name
        subprocess.run(["dumpimage", "-T", "flat_dt", "-p", str(index), "-o", out, fit],
                       check=True, stdout=subprocess.DEVNULL)
        cells = subprocess.check_output(["fdtget", "-t", "x", fit, f"/images/{node}/hash-1", "value"]).split()
        expected = b"".join(struct.pack(">I", int(cell, 16)) for cell in cells)
        if hashlib.sha256(out.read_bytes()).digest() != expected:
            raise ValueError(f"Bad {node} digest")
    model = subprocess.check_output(["fdtget", tmp / "board.dtb", "/", "model"], text=True).strip()
    if model != "CMCC SL1":
        raise ValueError(f"Unexpected FIT DTB model: {model}")
    # Support both the earlier bare legacy stream and the BSP's size trailer.
    stream = tmp / "Image.lz4"
    data = stream.read_bytes()
    expected_size = None
    if data.startswith(bytes.fromhex("02 21 4c 18")):
        offset = 4
        while len(data) - offset > 4:
            block_size, = struct.unpack_from("<I", data, offset)
            offset += 4 + block_size
            if not block_size or offset > len(data):
                raise ValueError("Invalid legacy LZ4 block length")
        if len(data) - offset == 4:
            expected_size, = struct.unpack_from("<I", data, offset)
            stream = tmp / "blocks.lz4"
            stream.write_bytes(data[:offset])
        elif offset != len(data):
            raise ValueError("Incomplete legacy LZ4 size trailer")
    subprocess.run(["lz4", "-d", "-q", stream, tmp / "Image"], check=True)
    if expected_size is not None and (tmp / "Image").stat().st_size != expected_size:
        raise ValueError("Decoded kernel length differs from the BSP size trailer")
    return tmp / "Image"


def simulator_initramfs(tmp):
    src = Path(__file__).with_name("nandsim-init").resolve()
    subprocess.run(["docker", "run", "--rm", "--platform", "linux/arm64", "--network", "none",
                    "-v", f"{src}:/sim-init:ro", "-v", f"{tmp}:/out", "cmcc-sl1-ubi:3.22",
                    "sh", "-ec", """
        mkdir /stage && cd /stage
        mkdir bin sbin lib dev proc sys newroot
        cp /bin/busybox bin/
        cp /lib/ld-musl-aarch64.so.1 lib/
        ln -s ld-musl-aarch64.so.1 lib/libc.musl-aarch64.so.1
        cp /usr/sbin/ubiattach /usr/sbin/ubiformat sbin/
        cp /sim-init init && chmod 755 init
        mknod dev/console c 5 1
        find . | cpio -o -H newc | gzip -1 > /out/verify-init.cpio.gz
    """], check=True)
    return tmp / "verify-init.cpio.gz"


def sign_in(guest, password, wake_serial=False):
    if wake_serial:
        # A virtual terminal may have printed its first prompt before the host opened it.
        for _ in range(4):
            if guest.expect(["login:", pexpect.TIMEOUT], timeout=2) == 0:
                break
            guest.send("\r")
        else:
            guest.expect("login:", timeout=5)
    else:
        guest.expect("login:")
    guest.send("root\r")
    guest.expect("Password:")
    guest.send(password + "\r")
    guest.expect(r"~ # |/ # ")


def login_check(command, password, kind):
    guest = pexpect.spawn(command[0], command[1:], encoding="utf-8", codec_errors="replace", timeout=60)
    try:
        guest.expect(r"CMCC_SL1_CUSTOM_INIT [^\r\n]+\r*\n")
        print(guest.after.strip())
        sign_in(guest, password)
        if kind == "usb":
            guest.sendline("while [ ! -c /dev/ttyACM0 ]; do sleep 1; done; "
                           "stty -F /dev/ttyACM0 raw -echo; exec microcom /dev/ttyACM0")
            sign_in(guest, password, wake_serial=True)
            guest.send("tty\r")
            guest.expect(r"\n/dev/ttyGS0\r*\n")
        # Split the marker so that a terminal echo of the command cannot pass the check.
        mount_test = "awk '$2 == \"/\" && $3 == \"ubifs\" {ok=1} END {exit !ok}' /proc/mounts" if kind == "ubi" else "true"
        guest.sendline("test \"$(id -u)\" = 0 && grep -qx 'ID=cmcc-sl1' /etc/os-release && "
                       "test \"$(readlink /proc/1/exe)\" = /bin/busybox && " + mount_test +
                       " && echo CMCC_LOGIN_\"VERIFIED\"")
        guest.expect(r"\nCMCC_LOGIN_VERIFIED\r*\n")
        print("CMCC_LOGIN_VERIFIED", kind)
    except (pexpect.TIMEOUT, pexpect.EOF):
        raise RuntimeError(guest.before[-2600:].replace(password, "[redacted]")) from None
    finally:
        guest.close(force=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("kind", choices=["fit", "ubi", "usb"])
    parser.add_argument("image", type=Path)
    parser.add_argument("password_file", type=Path)
    parser.add_argument("--sim-kernel", type=Path)
    args = parser.parse_args()
    if args.kind == "ubi" and not args.sim_kernel:
        parser.error("UBI verification needs --sim-kernel")
    with tempfile.TemporaryDirectory() as directory:
        tmp = Path(directory)
        machine = "virt,virtualization=on" if args.kind == "fit" else "virt"
        command = ["qemu-system-aarch64", "-M", machine, "-cpu", "cortex-a53", "-m", "128M",
                   "-nographic", "-monitor", "none", "-nic", "none", "-no-reboot"]
        if args.kind == "fit":
            kernel = fit_payloads(args.image, tmp)
            command += ["-kernel", str(kernel), "-append",
                        "earlycon=pl011,0x09000000 console=ttyAMA0 rdinit=/init panic=-1"]
        elif args.kind == "usb":
            command += ["-kernel", str(args.image), "-append", "console=ttyAMA0 rdinit=/init panic=-1"]
        else:
            disk = str(args.image.resolve()).replace(",", ",,")
            command += ["-kernel", str(args.sim_kernel), "-initrd", str(simulator_initramfs(tmp)),
                        "-append", "console=ttyAMA0 rdinit=/init panic=-1 nandsim.parts=360 "
                                   "nandsim.id_bytes=0xec,0xf1,0x00,0x95,0x40",
                        "-drive", f"if=none,file={disk},format=raw,readonly=on,id=ubi",
                        "-device", "virtio-blk-device,drive=ubi"]
        login_check(command, args.password_file.read_text().strip(), args.kind)

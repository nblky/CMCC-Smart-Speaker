#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Load the CMCC-MINI S1I diagnostic kernel through USB BootROM."""
import argparse
from contextlib import contextmanager
import ctypes as c
import ctypes.util
import glob
import hashlib
from pathlib import Path
import struct
import subprocess
import sys
from tempfile import TemporaryDirectory
import time

STOCK_SHA256 = 'b9259db7cf38ac26d88f95c67d285a73c14e626e48dfabcba2fb2498c1a5d709'
VID, PID = 0xa108, 0xc309
CPU_INFO = b'T 3 0 V '
SPL_ENTRY = 0x80001800
SPL_COPY_SIZE = 0x7000
KERNEL_ADDRESS = 0x81f00000
SHIM_ADDRESS = 0x81eff000
MAX_RAM_IMAGE = 16 * 1024 * 1024
UNCACHED_ALIAS = 0x20000000
BULK_OUT, BULK_IN = 0x01, 0x81

GET_CPU_INFO, SET_ADDRESS, SET_LENGTH, FLUSH_CACHES, START1, START2 = range(6)


def assemble(source, llvm_bin, work):
    obj = work / (source.stem + '.o')
    binary = obj.with_suffix('.bin')
    subprocess.run([
        llvm_bin / 'llvm-mc', '--triple=mipsel-linux-gnu', '--mcpu=mips32r2',
        '--filetype=obj', source, '-o', obj,
    ], check=True)
    subprocess.run([
        llvm_bin / 'llvm-objcopy', '--only-section=.text', '-O', 'binary', obj, binary,
    ], check=True)
    return binary.read_bytes()


def build_stage1(stock, wrapper):
    if hashlib.sha256(stock).hexdigest() != STOCK_SHA256:
        raise ValueError('Expected the verified CMCC-MINI S1I mtdblock0_uboot.img')
    flash_offset = 0x800
    stage = bytearray(stock[flash_offset:0x45a0])
    # Jump to the appended wrapper. The wrapper initializes the stock board
    # and returns to BootROM before the NAND boot path.
    for offset, expected, replacement in (
        (0x800, (0x40028007, 0), (0x08001568, 0)),
        (0xb0c, (0x3c048000, 0x0c00107a, 0x24844a6c, 0x3c02b000),
         (0x8fbf0014, 0x8fb00010, 0x03e00008, 0x27bd0018)),
    ):
        words = struct.Struct(f'<{len(expected)}I')
        at = offset - flash_offset
        if words.unpack_from(stage, at) != expected:
            raise ValueError(f'Unexpected SPL instructions at backup offset {offset:#x}')
        words.pack_into(stage, at, *replacement)
    stage.extend(wrapper)
    if len(stage) > 26 * 1024 - flash_offset:
        raise ValueError('DDR loader exceeds the BootROM cache window')
    return stage


def open_libusb():
    if sys.platform == 'win32':
        library = str(Path(sys.executable).with_name('libusb-1.0.dll'))
    else:
        library = ctypes.util.find_library('usb-1.0')
        if not library:
            library = next((str(path) for path in (
                Path('/opt/homebrew/lib/libusb-1.0.dylib'),
                Path('/usr/local/lib/libusb-1.0.dylib'),
            ) if path.is_file()), None)
        if not library:
            raise RuntimeError('Install libusb with: brew install libusb')
    lib = c.CDLL(library)
    lib.libusb_init.argtypes = [c.POINTER(c.c_void_p)]
    lib.libusb_open_device_with_vid_pid.argtypes = [c.c_void_p, c.c_uint16, c.c_uint16]
    lib.libusb_open_device_with_vid_pid.restype = c.c_void_p
    lib.libusb_claim_interface.argtypes = [c.c_void_p, c.c_int]
    lib.libusb_release_interface.argtypes = [c.c_void_p, c.c_int]
    lib.libusb_control_transfer.argtypes = [
        c.c_void_p, c.c_uint8, c.c_uint8, c.c_uint16, c.c_uint16, c.c_void_p, c.c_uint16, c.c_uint,
    ]
    lib.libusb_bulk_transfer.argtypes = [
        c.c_void_p, c.c_uint8, c.c_void_p, c.c_int, c.POINTER(c.c_int), c.c_uint,
    ]
    lib.libusb_close.argtypes = [c.c_void_p]
    lib.libusb_exit.argtypes = [c.c_void_p]
    lib.libusb_error_name.argtypes = [c.c_int]
    lib.libusb_error_name.restype = c.c_char_p
    return lib


class BootROM:
    def __init__(self, lib, device):
        self.lib = lib
        self.device = device

    def check(self, status, action):
        if status < 0:
            detail = self.lib.libusb_error_name(status).decode()
            raise RuntimeError(f'{action}: {detail}')
        return status

    def cpu_info(self):
        data = c.create_string_buffer(8)
        count = self.check(
            self.lib.libusb_control_transfer(self.device, 0xc0, GET_CPU_INFO, 0, 0, data, len(data), 1500),
            'Read BootROM CPU information',
        )
        return data.raw[:count]

    def request(self, opcode, value=0):
        self.check(self.lib.libusb_control_transfer(
            self.device, 0x40, opcode, value >> 16, value & 0xffff, None, 0, 2500,
        ), f'BootROM request {opcode:#x}')

    def transfer(self, endpoint, data, address):
        self.request(SET_ADDRESS, address)
        self.request(SET_LENGTH, len(data))
        count = c.c_int()
        self.check(self.lib.libusb_bulk_transfer(
            self.device, endpoint, data, len(data), c.byref(count), 2500,
        ), f'Bulk transfer to or from {address:#010x}')
        if count.value != len(data):
            raise RuntimeError(f'Short transfer at {address:#010x}')
        return data.raw

    def send(self, address, data):
        self.transfer(BULK_OUT, c.create_string_buffer(bytes(data), len(data)), address)

    def receive(self, address, length):
        return self.transfer(BULK_IN, c.create_string_buffer(length), address)


@contextmanager
def connect():
    lib = open_libusb()
    ctx = c.c_void_p()
    rom = BootROM(lib, None)
    rom.check(lib.libusb_init(c.byref(ctx)), 'Initialize libusb')
    try:
        rom.device = lib.libusb_open_device_with_vid_pid(ctx, VID, PID)
        if not rom.device:
            if sys.platform == 'win32':
                raise RuntimeError('请检查设备管理器中的 BootROM A108:C309，并用 Zadig 为它安装 WinUSB。')
            raise RuntimeError('Attach the CMCC-MINI S1I in USB download mode (a108:c309)')
        try:
            rom.check(lib.libusb_claim_interface(rom.device, 0), 'Claim BootROM USB interface')
            try:
                yield rom
            finally:
                lib.libusb_release_interface(rom.device, 0)
        finally:
            lib.libusb_close(rom.device)
    finally:
        lib.libusb_exit(ctx)


def initialize_ddr(rom, stage):
    if rom.cpu_info() != CPU_INFO:
        raise RuntimeError('Unexpected BootROM CPU information')
    if rom.receive(0x8000005c, 4) != bytes(4):
        raise RuntimeError('This BootROM has executed START1. Cold-start in USB download mode.')
    rom.send(SPL_ENTRY, stage)
    if rom.receive(SPL_ENTRY, len(stage)) != stage:
        raise RuntimeError('DDR loader cache readback mismatch')
    rom.request(SET_ADDRESS, SPL_ENTRY)
    rom.request(SET_LENGTH, SPL_COPY_SIZE)
    rom.request(START1, SPL_ENTRY)
    time.sleep(0.5)
    if rom.cpu_info() != CPU_INFO or rom.receive(0xa2000000, 4) != struct.pack('<I', 0x4d494e49):
        raise RuntimeError('DDR loader did not return its marker')
    patterns = {
        address: hashlib.shake_128(address.to_bytes(4, 'little')).digest(8192)
        for address in (0xa2000000, 0xa6000000)
    }
    for address, data in patterns.items():
        rom.send(address, data)
    for address, data in patterns.items():
        if rom.receive(address, len(data)) != data:
            raise RuntimeError(f'DDR readback mismatch at {address:#010x}')
        print(f'DDR readback matched at {address:#010x} ({len(data)} bytes)', flush=True)


def load_image(rom, cached_address, data, label, progress=None):
    address = cached_address + UNCACHED_ALIAS
    chunk_size = 64 * 1024
    for offset in range(0, len(data), chunk_size):
        chunk = data[offset:offset + chunk_size]
        rom.send(address + offset, chunk)
        if progress:
            progress(label + ' 上传', offset + len(chunk), len(data))
    for offset in range(0, len(data), chunk_size):
        chunk = data[offset:offset + chunk_size]
        if rom.receive(address + offset, len(chunk)) != chunk:
            raise RuntimeError(f'Image readback mismatch at {address + offset:#010x}')
        if progress:
            progress(label + ' 回读', offset + len(chunk), len(data))
    if not progress:
        print(f'Image readback matched at {address:#010x} ({len(data)} bytes)', flush=True)


def boot_image(stage, shim, kernel, progress=None):
    if not 0 < len(kernel) <= MAX_RAM_IMAGE or kernel.startswith(bytes.fromhex('27051956')):
        raise ValueError('Use a raw kernel RAM payload of at most 16 MiB')
    with connect() as rom:
        initialize_ddr(rom, stage)
        load_image(rom, KERNEL_ADDRESS, kernel, 'RAM 安装镜像', progress)
        load_image(rom, SHIM_ADDRESS, shim, 'RAM 启动入口', progress)
        rom.request(FLUSH_CACHES)
        rom.request(START2, SHIM_ADDRESS)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('stock_backup', type=Path)
    parser.add_argument('kernel', type=Path, help='Raw minis1-ram.bin from a CMCC-MINI S1I RAM image build')
    parser.add_argument('--llvm-bin', type=Path, default=Path('/opt/homebrew/opt/llvm/bin'))
    args = parser.parse_args()
    kernel = args.kernel.read_bytes()
    if not 0 < len(kernel) <= MAX_RAM_IMAGE or kernel.startswith(bytes.fromhex('27051956')):
        parser.error('Use the raw minis1-ram.bin payload, up to 16 MiB')
    source = Path(__file__).resolve().parent
    with TemporaryDirectory() as build:
        stage = build_stage1(args.stock_backup.read_bytes(), assemble(source / 'ddr-wrapper.S', args.llvm_bin, Path(build)))
        shim = assemble(source / 'enter-kernel.S', args.llvm_bin, Path(build))

    old_ports = set(glob.glob('/dev/cu.usbmodem*'))
    boot_image(stage, shim, kernel)

    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        ports = set(glob.glob('/dev/cu.usbmodem*')) - old_ports
        if ports:
            print('USB diagnostic terminal:', ', '.join(sorted(ports)))
            return
        time.sleep(0.25)
    raise RuntimeError('The USB diagnostic terminal did not enumerate')


if __name__ == '__main__':
    try:
        main()
    except (OSError, RuntimeError, ValueError, subprocess.CalledProcessError) as error:
        raise SystemExit(str(error)) from error

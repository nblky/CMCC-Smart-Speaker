#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""在 macOS 或 Windows 上通过 Micro-USB 首次安装 CMCC MINI-S1 固件。"""
import argparse
from contextlib import contextmanager
from datetime import datetime
import hashlib
import http.client
import ipaddress
import json
import os
from pathlib import Path
import runpy
import time

HERE = Path(__file__).resolve().parent
DEVICE, HOST = "192.168.78.1", "192.168.78.2"
USB_HEADER = {"X-CMCC-Installer": "1"}
PARTS = {
    "uboot": ("uboot.bin", 1 << 20),
    "nv": ("nv.bin", 1 << 20),
    "kernel": ("kernel.bin", 8 << 20),
    "recovery": ("recovery.bin", 16 << 20),
    "system": ("system.ubifs", 581 * 126976),
}


@contextmanager
def request(path, *, body=None, headers=None, timeout=8, address=DEVICE):
    source = (HOST, 0) if address == DEVICE else None
    conn = http.client.HTTPConnection(address, timeout=timeout, source_address=source)
    try:
        conn.request("GET" if body is None else "POST", path, body, headers or {})
        response = conn.getresponse()
        if response.status != 200:
            raise RuntimeError(f"USB HTTP {response.status} {response.read(2048).decode(errors='replace').strip()}")
        yield response
    finally:
        conn.close()


def installer_status():
    with request("/installer", headers=USB_HEADER) as response:
        status = json.load(response)
    if status.get("model") != "MINI-S1" or status.get("protocol") != 1:
        raise RuntimeError("USB 设备未运行配套的 MINI-S1 首刷环境")
    return status


def wait_for(get, seconds):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            return get()
        except (OSError, http.client.HTTPException, ValueError, RuntimeError) as error:
            last = error
            time.sleep(1)
    raise RuntimeError(f"等待 USB 设备超时。{last}")


def check_bundle():
    sums = dict(
        reversed(line.split(maxsplit=1)) for line in (HERE / "SHA256SUMS").read_text().splitlines()
    )
    payloads = ("ddr.bin", "entry.bin", "minis1-installer.bin", "firmware.tar.gz")
    for name in payloads:
        digest = hashlib.sha256()
        with (HERE / name).open("rb") as data:
            for chunk in iter(lambda: data.read(1 << 20), b""):
                digest.update(chunk)
        if digest.hexdigest() != sums.get(name):
            raise RuntimeError(f"{name} 校验失败，请重新解压刷机包")


def backup(destination):
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    checksums = {}
    for part, (filename, maximum) in PARTS.items():
        print(f"正在备份 {part}…", flush=True)
        target = destination / filename
        digest = hashlib.sha256()
        with request("/backup/" + part, headers=USB_HEADER, timeout=60) as response:
            length = int(response.getheader("Content-Length", "0"))
            if not 0 < length <= maximum:
                raise RuntimeError(f"{part} 备份长度异常")
            with target.open("xb") as data:
                remaining = length
                while remaining:
                    chunk = response.read(min(remaining, 1 << 20))
                    if not chunk:
                        raise RuntimeError(f"{part} 备份传输中断")
                    data.write(chunk)
                    digest.update(chunk)
                    remaining -= len(chunk)
                data.flush()
                os.fsync(data.fileno())
        checksums[part] = digest.hexdigest()
        if wait_for(installer_status, 8)["backups"].get(part) != checksums[part]:
            raise RuntimeError(f"{part} 在电脑和音箱上的 SHA-256 校验不同")
    with (destination / "SHA256SUMS").open("x") as manifest:
        for part, checksum in checksums.items():
            manifest.write(f"{checksum}  {PARTS[part][0]}\n")
        manifest.flush()
        os.fsync(manifest.fileno())
    return checksums


def firmware_status(address):
    with request("/api/firmware-status", address=address) as response:
        return json.load(response)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--check", action="store_true", help="启动 RAM 环境并核对设备")
    modes.add_argument("--verify-boot", action="store_true", help="在正常接法上电后验证 NAND 固件版本")
    parser.add_argument("--backup-dir", type=Path, help="将原机数据备份到指定的新目录")
    parser.add_argument("--address", type=ipaddress.IPv4Address, help="用音箱的 Wi-Fi IPv4 地址检查 NAND 启动")
    args = parser.parse_args()
    if args.address and not args.verify_boot:
        parser.error("--address 需要与 --verify-boot 一起使用")
    version = (HERE / "VERSION").read_text().strip()
    if args.verify_boot:
        status = wait_for(lambda: firmware_status(str(args.address or DEVICE)), 90)
        upgrade = status["upgrade"]
        if status["bootMode"] != "nand" or not status["settingsPersistent"] or not upgrade["installReady"]:
            raise RuntimeError("正常系统或配套 Recovery 尚未就绪")
        installed = upgrade.get("installedVersion")
        if installed and installed != version:
            raise RuntimeError(f"设备记录的版本为 {installed}，与首刷包 {version} 不同")
        print(f"从 NAND 启动成功，网页升级已就绪。Linux {status['kernel']}。")
        return

    check_bundle()
    try:
        first = installer_status()
    except (OSError, ValueError, RuntimeError, http.client.HTTPException):
        print("正在连接 BootROM 并校验内存镜像…", flush=True)
        boot = runpy.run_path(str(HERE / "ram-boot.py"))["boot_image"]
        boot((HERE / "ddr.bin").read_bytes(), (HERE / "entry.bin").read_bytes(),
             (HERE / "minis1-installer.bin").read_bytes())
        first = wait_for(installer_status, 100)
    print("已核对 MINI-S1 主板、原厂引导和 NAND 分区。", flush=True)
    if args.check:
        return
    if first["installed"]:
        print(f"本次 RAM 会话已安装固件 {first['installed']}。请正常接法重新上电。")
        return

    os.umask(0o077)
    destination = args.backup_dir or (Path.home() / "CMCC-MINI-S1-Backups" / datetime.now().strftime("%Y%m%d-%H%M%S"))
    checksums = backup(destination)
    print(f"备份及校验清单已保存到 {destination}", flush=True)
    approved = input(f"即将写入 {version} 的 kernel、system 和 Recovery。输入 FLASH 确认。 ")
    if approved != "FLASH":
        print("已取消。")
        return
    print("正在上传、验签、写入和回读。请保持供电与 USB 连接。", flush=True)
    headers = {**USB_HEADER, **{f"X-Backup-{name}": sha for name, sha in checksums.items()}}
    package = HERE / "firmware.tar.gz"
    with package.open("rb") as data:
        with request("/install", body=data, headers={
            **headers, "Content-Type": "application/octet-stream", "Content-Length": str(package.stat().st_size),
        }, timeout=420) as response:
            installed = response.read().decode().strip()
    if installed != version:
        raise RuntimeError(f"设备返回的安装版本不匹配 {installed}")
    print(f"{installed} 已写入并通过回读。请断电，解除 ID 与 GND 的短接，再正常接回上电。")
    if os.name == "nt":
        print("正常上电并配网后，运行 Flash.cmd --verify-boot --address 音箱Wi-Fi地址 检查启动。")
    else:
        print("正常上电后运行 python3 flash.py --verify-boot 检查启动。")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, EOFError, http.client.HTTPException) as e:
        raise SystemExit(str(e))

#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""在 macOS 或 Windows 上通过 Micro-USB 首次安装 CMCC-MINI S1I 固件。"""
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
import socket
import sys
from threading import Event, Thread
import time

HERE = Path(__file__).resolve().parent
DEVICE, HOST = "192.168.78.1", "192.168.78.2"
USB_HEADER = {"X-CMCC-Installer": "1"}
BACKUP_ATTEMPTS = 3
BACKUP_TIMEOUT = 120
PARTS = {
    "uboot": ("uboot.bin", 1 << 20),
    "nv": ("nv.bin", 1 << 20),
    "kernel": ("kernel.bin", 8 << 20),
    "recovery": ("recovery.bin", 16 << 20),
    "system": ("system.ubifs", 74 << 20),
}
INSTALL_STAGES = {
    "verify_package": "音箱正在校验机型、镜像与可写容量",
    "check_recovery": "正在读取现有 Recovery",
    "write_recovery": "正在写入 Recovery",
    "verify_recovery": "正在校验 Recovery",
    "write_system": "正在写入 system",
    "verify_system": "正在回读 system",
    "write_kernel": "正在写入 kernel",
    "verify_kernel": "正在回读 kernel",
    "sync": "正在同步写入结果",
}


class Progress:
    def __init__(self):
        self.label = None
        self.percent = -1
        self.last = 0
        self.interactive = sys.stdout.isatty()

    def update(self, label, done, total):
        now = time.monotonic()
        percent = done * 100 // total
        if label == self.label and done < total:
            if (self.interactive and now - self.last < 0.1) or (
                not self.interactive and percent // 10 == self.percent // 10
            ):
                return
        width = 20
        fill = done * width // total
        bar = "#" * fill + "-" * (width - fill)
        end = "\r" if self.interactive and done != total else "\n"
        print(f"{label} [{bar}] {percent:3d}%  {done:>{len(str(total))},}/{total:,} B",
              end=end, flush=True)
        self.label, self.percent, self.last = label, percent, now

    def finish_line(self):
        if self.interactive and 0 <= self.percent < 100:
            print(flush=True)
            self.percent = -1


class USBHTTPError(RuntimeError):
    def __init__(self, response):
        self.status = response.status
        detail = response.read(2048).decode(errors="replace").strip()
        super().__init__(f"USB HTTP {self.status} {detail}")


@contextmanager
def request(path, *, body=None, headers=None, timeout=8, address=DEVICE, sent=None):
    source = (HOST, 0) if address == DEVICE else None
    conn = http.client.HTTPConnection(address, timeout=timeout, source_address=source)
    try:
        conn.request("GET" if body is None else "POST", path, body, headers or {})
        if sent is not None:
            sent.set()
        with conn.getresponse() as response:
            if response.status != 200:
                raise USBHTTPError(response)
            yield response
    finally:
        conn.close()


def installer_status(timeout=8):
    with request("/installer", headers=USB_HEADER, timeout=timeout) as response:
        status = json.load(response)
    if status.get("model") != "CMCC-MINI S1I" or status.get("protocol") != 2:
        raise RuntimeError("USB 设备未运行配套的 CMCC-MINI S1I 首刷环境")
    return status


def wait_for(get, seconds):
    deadline = time.monotonic() + seconds
    last = None
    while time.monotonic() < deadline:
        try:
            return get()
        except (OSError, http.client.HTTPException, ValueError, RuntimeError) as error:
            last = error
            time.sleep(1)
    raise RuntimeError(f"等待 USB 设备超时。{last}")


def wait_for_installer():
    try:
        return wait_for(lambda: installer_status(timeout=2), 100)
    except RuntimeError as error:
        try:
            with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as probe:
                probe.bind((HOST, 0))
        except OSError:
            mask = "255.255.255.252"
            if os.name == "nt":
                adapter = "在设备管理器检查 USB NCM 网卡（硬件 ID 含 VID_1D6B&PID_0105）。"
            else:
                adapter = "请在系统网络设置中检查 CMCC-MINI S1I 的 USB 网卡。"
            detail = f"电脑未取得 USB 地址 {HOST}。{adapter} 可将该网卡 IPv4 手动设为 {HOST}，掩码 {mask}。"
        else:
            detail = f"电脑已持有 {HOST}，但 {DEVICE} 的 RAM 安装服务未响应。请确认 USB 网卡仍连接到当前电脑。"
        raise RuntimeError(
            f"RAM 安装镜像已上传并回读。{detail}\n"
            f"{error}\n本次尚未开始写入 NAND。可先运行 --check 重试。"
        ) from error


def boot_installer(progress):
    print("请将 CMCC-MINI S1I 完全断电，等待 5 秒，再用 Micro-USB 的 ID 接 GND 接法接回数据线并上电，进入 BootROM。", flush=True)
    print("如果设备已在 BootROM，保持供电和 USB 连接即可。", flush=True)
    if os.name == "nt":
        print("首次使用时，在 Zadig 中为 USB ID A108:C309 安装 WinUSB，再返回本窗口。", flush=True)
    else:
        print("BootROM 的 USB ID 是 A108:C309。", flush=True)
    if sys.stdin.isatty():
        input("进入 BootROM 后按 Enter 继续。")
    print("正在连接 BootROM 并初始化 DDR…", flush=True)
    boot = runpy.run_path(str(HERE / "ram-boot.py"))["boot_image"]
    try:
        boot((HERE / "ddr.bin").read_bytes(), (HERE / "entry.bin").read_bytes(),
             (HERE / "minis1-installer.bin").read_bytes(), progress.update)
    except (OSError, RuntimeError, ValueError):
        progress.finish_line()
        raise
    print("正在等待音箱从 RAM 启动并切换到 USB 网卡，请保持连接…", flush=True)
    return wait_for_installer()


def check_bundle():
    sums = dict(
        reversed(line.split(maxsplit=1)) for line in (HERE / "SHA256SUMS").read_text().splitlines()
    )
    payloads = ("ddr.bin", "entry.bin", "minis1-installer.bin", "firmware.tar.gz", "MODE")
    for name in payloads:
        digest = hashlib.sha256()
        with (HERE / name).open("rb") as data:
            for chunk in iter(lambda: data.read(1 << 20), b""):
                digest.update(chunk)
        if digest.hexdigest() != sums.get(name):
            raise RuntimeError(f"{name} 校验失败，请重新解压刷机包")
    mode = (HERE / "MODE").read_text().strip()
    if mode not in ("install", "recovery-only"):
        raise RuntimeError("无法识别安装模式，请重新解压刷机包")
    return mode


def dump_uboot(destination, status):
    expected = status.get("ubootSHA256")
    if not expected:
        error = status.get("preflightError", "当前 RAM 安装环境没有提供 U-Boot 读数")
        raise RuntimeError(f"{error}\n若仍在使用旧版 RAM 环境，请断电重进 BootROM 后运行新版工具。")
    _, length = PARTS["uboot"]
    with request("/diagnostic/uboot", headers=USB_HEADER, timeout=30) as response:
        if response.getheader("Content-Length") != str(length):
            raise RuntimeError("U-Boot 备份长度异常")
        payload = response.read(length)
    checksum = hashlib.sha256(payload).hexdigest()
    if len(payload) != length or checksum != expected:
        raise RuntimeError("U-Boot 备份校验失败")
    with destination.open("xb") as output:
        output.write(payload)
        output.flush()
        os.fsync(output.fileno())
    print(f"U-Boot 已只读导出到 {destination.resolve()}", flush=True)
    print(f"SHA-256 {checksum}，坏块 {status.get('ubootBadBlocks', '未知')}。本次未写入 NAND。", flush=True)


def backup_partition(part, data, maximum, label, progress, resume):
    digest = hashlib.sha256()
    length = None
    for attempt in range(BACKUP_ATTEMPTS):
        offset = data.tell()
        if offset and not resume:
            data.seek(0)
            data.truncate()
            digest = hashlib.sha256()
            offset = 0
        path = f"/backup/{part}"
        if offset:
            path += f"?offset={offset}"
        try:
            with request(path, headers=USB_HEADER, timeout=BACKUP_TIMEOUT) as response:
                received_length = int(response.getheader("Content-Length", "0")) + offset
                if (not offset < received_length <= maximum
                        or (length is not None and length != received_length)
                        or response.getheader("X-Backup-Offset", "0") != str(offset)):
                    raise RuntimeError(f"{part} 备份长度或续传偏移异常")
                length = received_length
                progress.update(label, offset, length)
                while offset < length:
                    chunk = response.read1(min(length - offset, 1 << 16))
                    if not chunk:
                        raise http.client.IncompleteRead(b"", length - offset)
                    data.write(chunk)
                    digest.update(chunk)
                    offset += len(chunk)
                    progress.update(label, offset, length)
            return digest.hexdigest()
        except (ConnectionError, TimeoutError, http.client.HTTPException, USBHTTPError) as error:
            if isinstance(error, USBHTTPError) and error.status != 409:
                raise
            if attempt == BACKUP_ATTEMPTS - 1:
                raise RuntimeError(f"{part} 备份在 {offset:,} B 处中断：{error}") from error
            progress.finish_line()
            retry = f"从 {offset:,} B 续传" if offset and resume else "重读该分区"
            print(f"{part} 备份连接中断，{retry}（重试 {attempt + 1}/{BACKUP_ATTEMPTS - 1}）。", flush=True)
            time.sleep(2)


def backup(destination, progress, resume):
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    checksums = {}
    for index, (part, (filename, maximum)) in enumerate(PARTS.items(), 1):
        label = f"原厂备份 {index}/{len(PARTS)} · {part}"
        print(f"{label} · 等待音箱读取…", flush=True)
        target = destination / filename
        temporary = target.with_suffix(target.suffix + ".part")
        with temporary.open("xb") as data:
            try:
                checksum = backup_partition(part, data, maximum, label, progress, resume)
            except RuntimeError as error:
                try:
                    status = installer_status(timeout=3)
                except (OSError, RuntimeError, ValueError, http.client.HTTPException):
                    raise error from None
                if detail := status.get("backupErrors", {}).get(part):
                    raise RuntimeError(f"{error}\n音箱读取 {part} 时报告 {detail}") from error
                raise
            data.flush()
            os.fsync(data.fileno())
        status = wait_for(installer_status, 8)
        if detail := status.get("backupErrors", {}).get(part):
            raise RuntimeError(f"音箱读取 {part} 失败：{detail}")
        if status["backups"].get(part) != checksum:
            raise RuntimeError(f"{part} 在电脑和音箱上的 SHA-256 校验不同")
        temporary.rename(target)
        checksums[part] = checksum
        print(f"{part} 的 SHA-256 校验通过。", flush=True)
    with (destination / "SHA256SUMS").open("x") as manifest:
        for part, checksum in checksums.items():
            manifest.write(f"{checksum}  {PARTS[part][0]}\n")
        manifest.flush()
        os.fsync(manifest.fileno())
    return checksums


def upload_chunks(data, length, progress):
    label = "固件上传"
    sent = 0
    progress.update(label, sent, length)
    for chunk in iter(lambda: data.read(1 << 16), b""):
        yield chunk
        sent += len(chunk)
        progress.update(label, sent, length)


def install_status():
    with request("/progress", headers=USB_HEADER, timeout=5) as response:
        return json.load(response)


def show_install_stages(sent, stop):
    while not sent.wait(0.2):
        if stop.is_set():
            return
    print("等待音箱校验、写入并回读。请保持供电与 USB 连接。", flush=True)
    previous = None
    while not stop.is_set():
        try:
            stage = install_status().get("stage")
        except (OSError, http.client.HTTPException, ValueError, RuntimeError):
            stop.wait(1)
            continue
        if stage != previous and stage in INSTALL_STAGES:
            print(f"{INSTALL_STAGES[stage]}…", flush=True)
        previous = stage
        stop.wait(0.5)


def install(package, checksums, progress, recovery_only):
    length = package.stat().st_size
    headers = {
        **USB_HEADER, **{f"X-Backup-{name}": sha for name, sha in checksums.items()},
        "Content-Type": "application/octet-stream", "Content-Length": str(length),
    }
    sent, stop = Event(), Event()
    monitor = Thread(target=show_install_stages, args=(sent, stop), daemon=True)
    monitor.start()
    try:
        with package.open("rb") as data:
            path = "/recovery-only" if recovery_only else "/install"
            with request(path, body=upload_chunks(data, length, progress), headers=headers,
                         timeout=420, sent=sent) as response:
                return response.read().decode().strip()
    finally:
        stop.set()
        monitor.join()


def check_interrupted_install(version, error):
    try:
        status = wait_for(install_status, 12)
    except (OSError, RuntimeError, ValueError, http.client.HTTPException):
        status = {}
    if status.get("stage") == "complete" and status.get("installed") == version:
        return version
    if status.get("stage") == "failed":
        raise RuntimeError(f"音箱报告安装失败。{status.get('error', '')}") from error
    stage = INSTALL_STAGES.get(status.get("stage"), "暂时无法读取")
    raise RuntimeError(
        f"安装连接中断。{error}\n最后查询到的状态为「{stage}」。"
        "\n请保持供电和 USB 连接，可运行 Flash.cmd --install-status 查询刷写结果。"
    ) from error


def firmware_status(address):
    with request("/api/firmware-status", address=address) as response:
        return json.load(response)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--check", action="store_true", help="启动 RAM 环境并核对设备")
    modes.add_argument("--verify-boot", action="store_true", help="在正常接法上电后验证 NAND 固件版本")
    modes.add_argument("--dump-uboot", type=Path, metavar="FILE", help="只读导出 U-Boot 到指定的新文件")
    modes.add_argument("--install-status", action="store_true", help="只读查询当前 RAM 刷机结果")
    modes.add_argument("--recovery-only", action="store_true", help="核对已安装的过渡固件，仅更新 Recovery")
    parser.add_argument("--backup-dir", type=Path, help="将原机数据备份到指定的新目录")
    parser.add_argument("--address", type=ipaddress.IPv4Address, help="用音箱的 Wi-Fi IPv4 地址检查 NAND 启动")
    args = parser.parse_args()
    if args.address and not args.verify_boot:
        parser.error("--address 需要与 --verify-boot 一起使用")
    if args.install_status:
        status = install_status()
        print(json.dumps(status, ensure_ascii=False))
        return
    version = (HERE / "VERSION").read_text().strip()
    if args.verify_boot:
        status = wait_for(lambda: firmware_status(str(args.address or DEVICE)), 90)
        upgrade = status["upgrade"]
        if status["bootMode"] != "nand" or not status["settingsPersistent"] or not upgrade["installReady"]:
            raise RuntimeError("正常系统或配套 Recovery 尚未就绪")
        installed = upgrade.get("installedVersion")
        if installed and installed != version:
            raise RuntimeError(f"设备记录的版本为 {installed}，与首刷包 {version} 不同")
        print(f"从 NAND 启动成功，网页升级已就绪。{status['kernel']}。")
        return

    recovery_only = check_bundle() == "recovery-only" or args.recovery_only
    if recovery_only:
        print("过渡模式：只更新 Recovery，要求设备已装入本次过渡包的系统和内核。", flush=True)
    progress = Progress()
    try:
        first = installer_status(timeout=2)
    except (OSError, ValueError, RuntimeError, http.client.HTTPException):
        first = boot_installer(progress)
    if args.dump_uboot:
        dump_uboot(args.dump_uboot, first)
        return
    if first.get("preflightError"):
        if first.get("ubootSHA256"):
            launcher = "Flash.cmd" if os.name == "nt" else "python3 flash.py"
            print(f"设备 U-Boot SHA-256 {first['ubootSHA256']}，坏块 {first['ubootBadBlocks']}。", flush=True)
            print(f"可运行 {launcher} --dump-uboot mini-s1-uboot.bin 只读导出。", flush=True)
        raise RuntimeError(f"已连接 RAM 安装服务，设备预检失败。{first['preflightError']}\n本次尚未开始写入 NAND。")
    print("已核对 CMCC-MINI S1I 主板、原厂引导和 NAND 分区。", flush=True)
    if args.check:
        return
    if first["installed"]:
        print(f"本次 RAM 会话已安装固件 {first['installed']}。请正常接法重新上电。")
        return

    os.umask(0o077)
    destination = args.backup_dir or (Path.home() / "CMCC-MINI-S1-Backups" / datetime.now().strftime("%Y%m%d-%H%M%S"))
    try:
        checksums = backup(destination, progress, first.get("backupResume", False))
    except (OSError, RuntimeError, ValueError, http.client.HTTPException) as error:
        progress.finish_line()
        raise RuntimeError(f"{error}\n备份未完成。本次尚未开始写入 NAND。") from error
    print(f"备份及校验清单已保存到 {destination}", flush=True)
    action, token = ("只更新 Recovery", "RECOVERY") if recovery_only else ("写入 kernel、system 和 Recovery", "FLASH")
    approved = input(f"版本 {version}，即将{action}。输入 {token} 确认。 ")
    if approved != token:
        print("已取消。")
        return
    print("正在上传固件。请保持供电与 USB 连接。", flush=True)
    try:
        installed = install(HERE / "firmware.tar.gz", checksums, progress, recovery_only)
    except (OSError, http.client.HTTPException) as error:
        progress.finish_line()
        installed = check_interrupted_install(version, error)
    finally:
        progress.finish_line()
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

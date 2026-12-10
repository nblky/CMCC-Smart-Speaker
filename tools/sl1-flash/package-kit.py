"""Bundle all six native clients and the selected signed SL1 A/B update."""
import hashlib
import sys
import zipfile
from pathlib import Path

root = Path(sys.argv[1])
dest = root / "host-flasher"
firmware = root / "firmware" / "CMCC-SL1-ab-update.tar.gz"
files = [dest / ("sl1-flash-" + os + "-" + arch + (".exe" if os == "windows" else ""))
         for os in ("darwin", "linux", "windows") for arch in ("amd64", "arm64")]
factory = len(sys.argv) == 3 and sys.argv[2] == "factory"
if factory:
    firmware = root / "firmware" / "CMCC-SL1-factory-install.zip"
files.append(firmware)
checksums = "".join(f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n" for path in files)
guide = """CMCC-SL1 双槽升级工具

适用于已经安装自制 A/B 引导、可以打开管理页的 CMCC-SL1。
用 Micro-USB 数据线连接，管理员可通过 USB 网口 192.168.77.1 访问音箱。
将 ZIP 解压到同一目录，打开终端，进入该目录。

Apple Silicon Mac
  ./sl1-flash-darwin-arm64 status
  ./sl1-flash-darwin-arm64 check CMCC-SL1-ab-update.tar.gz
  ./sl1-flash-darwin-arm64 install CMCC-SL1-ab-update.tar.gz

Windows ARM64 PowerShell
  .\\sl1-flash-windows-arm64.exe status
  .\\sl1-flash-windows-arm64.exe install CMCC-SL1-ab-update.tar.gz

Intel/AMD 的 64 位处理器选择 amd64 文件。Linux 选择 linux 文件。
如果使用 Wi-Fi，可在子命令前指定 -addr http://音箱IP 。
如果设备启用了网页登录，设置环境变量 SL1_WEB_PASSWORD 再运行。
install 会进行包校验、写备用槽、读回、重启和新槽健康确认。
"""
target = dest / "CMCC-SL1-AB-flasher.zip"
if factory:
    target = dest / "CMCC-SL1-factory-kit.zip"
    guide = (Path(__file__).resolve().parents[2] / "boards/cmcc-sl1/factory/README.md").read_text()
temp = target.with_suffix(".zip.tmp")
try:
    with zipfile.ZipFile(temp, "w") as kit:
        for path in files:
            kit.write(path, path.name, compress_type=zipfile.ZIP_STORED if path == firmware else zipfile.ZIP_DEFLATED)
        kit.writestr("SHA256SUMS", checksums)
        kit.writestr("使用说明.txt", guide)
    temp.replace(target)
finally:
    temp.unlink(missing_ok=True)

# CMCC-MINI S1I 首次刷机

适用于使用 X1830、`miniS1-box-v2` 主板和本工具支持的原厂 U‑Boot 的 CMCC-MINI S1I。首次安装使用 Micro‑USB 的 BootROM 下载模式。包内含 RAM 安装环境、配套 Recovery 和普通固件。旧项目系统已装过渡包时请使用 Recovery-Only 工具，或运行 `python3 flash.py --recovery-only`，只确认 `RECOVERY`。

## 在 Mac 上安装

1. 准备 Python 3.9 或更新版本与 libusb。使用 Homebrew 可执行 `brew install python libusb`。
2. 连接一台 MINI‑S1。让音箱完全断电，用已验证的 Micro‑USB ID 接 GND 接法重新上电，进入 BootROM。Mac 上应出现 USB 设备 `a108:c309`。保持电源和数据线连接。
3. 解压 ZIP，双击「刷机.command」，也可在该目录运行 `python3 flash.py`。想先检测设备时，运行 `python3 flash.py --check`。
4. 等待自动备份完成，核对屏幕上的路径和固件版本，输入 `FLASH` 开始。待工具报告写入和回读通过后，再断电、解除 ID 与 GND 的短接、正常接回上电。
5. 运行 `python3 flash.py --verify-boot` 检查 NAND 启动及 Recovery。网页地址为 [USB 管理页](http://192.168.78.1/)，后续通过 [系统升级](http://192.168.78.1/#system) 上传同型号普通包。

Mac 默认通过 USB 以 DHCP 获取 `192.168.78.2`。如果系统一直未分配该地址，可在 macOS 网络设置里给音箱的 USB 网卡手动设为 `192.168.78.2`，子网掩码 `255.255.255.252`。

默认备份到 `~/CMCC-MINI-S1-Backups/` 下的时间戳目录，也可用 `--backup-dir` 指定新目录。备份包含原机 U‑Boot、NV、内核、Recovery 和系统 UBI 逻辑卷，并附 SHA-256 清单。安装只写入 `kernel`、`recovery` 和 `system`。刷写期间若连接中断，保持供电，待音箱上正在进行的操作结束后再检查；必要时重新进入 BootROM 并运行工具，保存好第一次的备份。

## 构建发布包

在仓库根目录先按 MINI S1I 构建文档生成普通网页升级包和配套 Recovery。然后提供已知的原厂 `mtdblock0_uboot.img` 并打包。

```sh
make BOARD=cmcc-mini-s1i web-upgrade
make BOARD=cmcc-mini-s1i first-install-tool MINIS1_STOCK_UBOOT=/path/to/mtdblock0_uboot.img
```

输出是 `out/cmcc-mini-s1i/installer/CMCC-MINI-S1I-First-Install.zip`。可通过 `MINIS1_INSTALL_PACKAGE`、`MINIS1_INSTALL_RECOVERY` 指定已有升级包和 Recovery，通过 `MINIS1_LLVM_BIN` 指定打包机上的 LLVM。发布 ZIP 包含启动所需的 DDR 初始化片段、入口程序与固件，操作端只需要 Python 和 libusb。

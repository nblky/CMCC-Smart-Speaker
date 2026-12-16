# CMCC-MINI S1I 原厂机首刷（Windows）

适用于 Windows 11 x64 或 ARM64，及使用 X1830、`miniS1-box-v2` 主板和已知原厂 U‑Boot 的 CMCC-MINI S1I。ZIP 内含普通固件、配套 Recovery、Python 和 libusb。旧项目系统已装过渡包时请使用 Recovery-Only 工具，或运行 `Flash.cmd --recovery-only`，只确认 `RECOVERY`。

支持已核对的 U‑Boot 2013.07 原厂构建，日期分别为 2019 年 3 月 5 日和 2019 年 5 月 9 日。两份构建共用首刷包，通过完整分区的 SHA‑256 识别。

1. 解压整个 ZIP，双击 `Flash.cmd`。首次连接时，按窗口提示完全断电，用已验证的 Micro‑USB ID 接 GND 接法重新上电，进入 BootROM。
2. 首次使用时，用 Zadig 的「Options → List All Devices」找到 USB ID 为 `A108:C309` 的设备，选择 `WinUSB` 并安装。驱动安装需要管理员权限。返回刷机窗口按 Enter，工具会显示 RAM 镜像上传和回读的进度。 [Zadig 官网](https://zadig.akeo.ie/)
3. 音箱进入 RAM 安装环境后，Windows 会识别 USB NCM 网卡。虚拟机弹出 USB 设备选择时，把重新枚举的 MINI‑S1 接到运行刷机工具的同一台 Windows 虚拟机。想先核对型号和 NAND，可在命令行运行 `Flash.cmd --check`。
4. 工具按分区显示原厂备份进度，默认保存到 `%USERPROFILE%\CMCC-MINI-S1-Backups\`。五项 SHA-256 校验通过后，输入 `FLASH`。固件上传时显示字节进度，随后显示音箱端的校验、写入及回读阶段。等工具报告完成，再断电，解除 ID 与 GND 的短接并正常上电。
5. 正常启动后，把音箱接入 Wi‑Fi，从音箱的 Wi‑Fi IPv4 地址打开管理页。也可运行 `Flash.cmd --verify-boot --address <音箱的 Wi-Fi IPv4 地址>`，检查 NAND 和配套 Recovery。后续从 `#system` 上传同型号普通包。如果升级需要在 Recovery 里重新上传，继续通过 Micro‑USB 访问 `http://192.168.78.1/`。

原厂备份遇到短暂连接中断时会自动重试。使用本版 RAM 安装环境时，工具会从当前分区已接收的位置继续，分区完整传输并通过 SHA‑256 校验后才保存为正式备份文件。若之前加载了旧版 RAM 环境，先断电重进 BootROM，再运行本版 `Flash.cmd`。

固件上传后若 Windows 等待结果超时，请保持供电与 USB 连接。在同一个 Windows 刷机目录运行 `Flash.cmd --install-status` 可查询当前阶段。返回 `complete` 和已安装版本后，可以解除 ID 与 GND 短接并正常上电。返回 `failed` 会附带错误信息。

常规固件、RAM 安装环境与配套 Recovery 默认使用 CDC NCM，通过 USB DHCP 分配 `192.168.78.2`。若 Windows 已显示 USB NCM 网卡但一直未获取地址，可将这块网卡的 IPv4 地址手动设为 `192.168.78.2`，子网掩码为 `255.255.255.252`。NCM 阶段的 USB ID 是 `1D6B:0105`，使用 Windows 自带的 NCM 驱动。

备份也可用 `Flash.cmd --backup-dir "D:\CMCC-MINI S1I-Backup"` 保存到指定的新目录。首次安装保留 U‑Boot、NV 和 userdata。请保存好首次备份及其校验清单。

如果预检报告 `unrecognized CMCC-MINI S1I factory bootloader`，可在刷机工具目录运行 `Flash.cmd --dump-uboot mini-s1-uboot.bin`，只读导出 1 MiB 的 U‑Boot 数据和 SHA‑256，用于与支持的原厂版本比对。若上一轮加载的是旧版工具的 RAM 环境，先断电重进 BootROM，再运行新版命令。

## 构建

先构建普通固件，然后在仓库根目录运行下列命令。打包机使用 Python 3、LLVM 和可读取 7z 的 bsdtar。DDR 加载器从 2019 年 3 月 5 日的原厂备份生成，已在两份构建对应的设备上启动 RAM 环境。

```sh
make BOARD=cmcc-mini-s1i web-upgrade
make BOARD=cmcc-mini-s1i first-install-tool-windows MINIS1_STOCK_UBOOT=/path/to/mtdblock0_uboot.img
```

输出位于 `out/cmcc-mini-s1i/installer-windows/CMCC-MINI-S1I-First-Install-Windows.zip`。

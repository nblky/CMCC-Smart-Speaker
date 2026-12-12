# CMCC MINI-S1 原厂机首刷（Windows）

适用于 Windows 11 x64 或 ARM64，及使用 X1830、`miniS1-box-v2` 主板和已知原厂 U‑Boot 的 MINI‑S1。ZIP 内含签名固件、配套 Recovery、Python 和 libusb。

1. 解压整个 ZIP。拔掉音箱电源，用已验证的 Micro‑USB ID 接 GND 接法重新上电，进入 BootROM。
2. 第一次连接时，用 Zadig 的「Options → List All Devices」找到 USB ID 为 `A108:C309` 的设备，选择 `WinUSB` 并安装。驱动安装需要管理员权限，USB ID 以界面上显示的为准。 [Zadig 官网](https://zadig.akeo.ie/)
3. 双击 `Flash.cmd`。音箱进入 RAM 安装环境后，Windows 会识别 USB NCM 网卡。想先核对型号和 NAND，可在命令行运行 `Flash.cmd --check`。
4. 等工具把原机备份到 `%USERPROFILE%\CMCC-MINI-S1-Backups\` 并完成 SHA-256 校验，输入 `FLASH`。等待 `kernel`、`system` 和 `recovery` 三项写入及回读通过，再断电，解除 ID 与 GND 的短接并正常上电。
5. 正常启动后，把音箱接入 Wi‑Fi，从音箱的 Wi‑Fi IPv4 地址打开管理页。也可运行 `Flash.cmd --verify-boot --address <音箱的 Wi-Fi IPv4 地址>`，检查 NAND 和配套 Recovery。后续从 `#system` 上传签名包。如果升级需要在 Recovery 里重新上传，继续通过 Micro‑USB 访问 `http://192.168.78.1/`。

RAM 安装环境与配套 Recovery 通过 USB DHCP 分配 `192.168.78.2`。若 Windows 已显示 USB NCM 网卡但一直未获取地址，可将这块网卡的 IPv4 地址手动设为 `192.168.78.2`，子网掩码为 `255.255.255.252`。常规固件的 USB 网卡延用 ECM，Windows 下常规管理请走 Wi‑Fi。

备份也可用 `Flash.cmd --backup-dir "D:\MINI-S1-Backup"` 保存到指定的新目录。首次安装保留 U‑Boot、NV 和 userdata。请保存好首次备份及其校验清单。

## 构建

先构建签名固件，然后在仓库根目录运行下列命令。打包机使用 Python 3、LLVM 和可读取 7z 的 bsdtar。

```sh
make BOARD=mini-s1 web-upgrade
make BOARD=mini-s1 first-install-tool-windows MINIS1_STOCK_UBOOT=/path/to/mtdblock0_uboot.img
```

输出位于 `out/mini-s1/installer-windows/CMCC-MINI-S1-First-Install-Windows.zip`。

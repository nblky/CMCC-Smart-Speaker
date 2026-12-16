# CMCC 智能音箱 · @VERSION@

本批是开发固件。选择与音箱型号和当前系统匹配的入口。先备份本机，使用可靠电源和数据线，一次只连接一台。只安装来源可信的固件。SHA-256 用于校验完整性，不能证明发布者身份。

| 当前情况 | 使用目录 | 完成标志 |
| --- | --- | --- |
| 原厂系统 | `first-install/对应机型` | 新系统启动，持久设置就绪，系统页显示正确版本 |
| 旧项目签名固件 | `transition/对应机型` | S1 检查独立 Recovery，SL1 等待 A/B 启动确认 |
| 已安装新版系统 | `web-upgrade` | 在「系统 → 固件升级」提交同型号普通包，重启后核对版本 |

`tools` 提供通用 Web 升级工具和 S1 的 USB 工具。首刷、过渡和普通升级是三个不同入口。不需要为完成过渡再刷一遍同版普通包。旧系统设置不导入，迁移后重新配网、配对和配置服务。新版之间升级保留新设置。

## 原厂首刷

### CMCC-S1

本批 `CMCC-S1-First-Install-1488.img` 适用于已核对的 AXG 引导与分区布局。已发现不同的原厂 BL33 版本。先用本机 8 MiB 逻辑 TPL 分区备份运行 `python3 tools/check-tpl.py 本机tpl.bin`。不匹配时停止使用此首刷包和回退包。这个检查仅比对 TPL，不检查实机其他分区。配套文件摘要如下。

- BL2 的 SHA-256 为 `251c0f9b0212c5acc07b7d2700dc14ed0e6a6a3e910cce491cb065f96dfc0bf1`。
- 原厂 USB FIP 的 SHA-256 为 `843db51d12d64bdf9a60bd5fb8a00c6e03d9f295ee294f415e6d83576d657aa5`。
- 原厂 boot-multidtb.img 的 SHA-256 为 `c4aa33ec39cbece13771abe05b1df5e7d06674870996a6f32b66fe851fdc054c`。

使用 `tools/Aml_Burn_Tool.zip` 内的 Windows 工具，导入首刷 IMG。按分区写入，关闭全盘擦除、擦除引导和重分区，保留 `data`。核对写入项为 `_aml_dtb`、`boot`、`system`、`recovery`、`tpl`。如果工具不支持保留其他分区，请停止。引导写入期间断电可能导致无法启动。该工具来自本机原项目，另行分发前请确认工具许可。

引导提供最高 1488 MHz。进入系统后检查 `/sys/devices/system/cpu/cpufreq/policy0/`，应看到 `cpuinfo_max_freq` 为 1488000，`scaling_max_freq` 不超过 1200000，单位 kHz。仅需恢复匹配的原厂 1200 MHz 引导时，用 `rollback/CMCC-S1-TPL-1200-rollback.img`，它只写 `tpl`，不恢复系统和用户数据。

### CMCC-SL1

适用于 MT8516、ESMT F59L1G81MB 128 MiB NAND 版本。`terminal` 中的程序已内嵌首装固件，选择 Windows、macOS（darwin）或 Linux 与电脑架构对应的一个。Apple Silicon 选 darwin-arm64。解压到可写目录，在终端运行，先选 1 完整备份。按提示断电，按住两个音量键连接并上电，握手成功后松开。再选 2 使用同机备份首装，等待 ROOTFS2、BOOTIMG2 和 UBOOT 全部读回成功后按提示冷启动。首次从 B 升到 A 会覆盖保留的原厂 A 槽。独立的 `CMCC-SL1-factory-install.zip` 供分步模式和校验使用，不能上传到 Web。

### CMCC-MINI S1I

适用于 X1830、miniS1-box-v2 和受支持的原厂 U-Boot。选择 macOS 或 Windows 版 ZIP，完整解压，按包内说明操作。macOS 需 Python 和 libusb，运行「刷机.command」。Windows 启动 `Flash.cmd`。两版均内置同批普通固件和配套 Recovery。此批不提供 MINI 过渡包。

## 旧项目过渡与日常更新

- S1 旧签名系统在旧网页上传 `cmcc-s1-from-legacy.tar.gz`。确认新系统已从 NAND 启动且数据卷正常后，如果提示旧 Recovery，再用 USB 工具单独写 `CMCC-S1-recovery-only.img`。确认只写 `recovery`，禁止全盘擦除、擦除引导、重分区。此流程保留现有 TPL，不新增 1488 MHz 档位。
- SL1 旧签名系统在旧网页上传 `cmcc-sl1-from-legacy.tar.gz`，等待备用槽写入、回读和试启动确认。无需独立更新 Recovery。
- S1、MINI 的 USB Web 地址为 `192.168.78.1`，SL1 为 `192.168.77.1`。日常更新直接选 `web-upgrade` 中同型号的 `.tar.gz`，无需解压。MINI 若进入 USB Recovery，请在 USB 管理页再次上传同一文件。

## 命令行工具

可选的 `tools/cmcc-update.py` 使用 Python 3.10 或更新版本的标准库。默认仅离线检查清单和镜像摘要。过渡包的签名由音箱旧系统校验。指定 `--device` 后，工具核对设备型号并上传暂存校验。只有附加 `--install` 且再次输入完整机型，才会发出安装请求。使用 USB 管理连接或可信局域网，音箱 Web 使用明文 HTTP。建议先通过浏览器确认管理地址。

```sh
python3 tools/cmcc-update.py web-upgrade/CMCC-S1-web-upgrade.tar.gz
python3 tools/cmcc-update.py web-upgrade/CMCC-S1-web-upgrade.tar.gz --device 192.168.78.1
python3 tools/cmcc-update.py web-upgrade/CMCC-S1-web-upgrade.tar.gz --device 192.168.78.1 --install
```

## 页面检查

概览点「闹钟与计时器」，单次、每天、周一至周五和周末闹钟持久保存。默认 UTC+08:00，固定偏移不自动切换夏令时。断电重启会清除倒计时。通过播放键或页面停止响铃。声音页提供最大音量衰减、开机音量、音频保持、音调、响度增强、提示音和十段均衡器。S1 和 SL1 首次启动默认关闭 ESPHome 与 Sendspin，更新后保留已保存的开关。诊断页可通过 USB 或已设置密码并登录的 Wi-Fi 会话保存现场和下载报告。

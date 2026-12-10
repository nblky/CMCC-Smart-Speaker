# CMCC-SL1 原厂首装候选套件

适配基线为晓言 CMCC-SL1，ESMT F59L1G81MB 128 MiB NAND，原厂 ROOTFS1 构建号 20190420022455。套件含六个主机端程序和签名的 CMCC-SL1-factory-install.zip。设备侧 A/B 网页升级使用另一种包。

## USB 备份

将套件解压到本机目录，保留固件 ZIP。Windows 选 windows，Linux 选 linux，Mac 选 darwin。Apple Silicon 和 Windows on ARM 选 arm64，Intel/AMD 64 位选 amd64。以下示例使用 Apple Silicon。

    ./sl1-flash-darwin-arm64 factory-check CMCC-SL1-factory-install.zip
    ./sl1-flash-darwin-arm64 factory-backup CMCC-SL1-factory-install.zip ./SL1-before-install
    ./sl1-flash-darwin-arm64 factory-backup-check CMCC-SL1-factory-install.zip ./SL1-before-install

采集需要 Python 3.11 或更新版本、PyUSB 和可被 PyUSB 加载的 libusb 1.0。Mac 可用 Homebrew 安装 libusb，Linux 使用系统 libusb 及该 USB 设备的访问权限，Windows 使用对应主机架构的 libusb 和绑定到 BROM 接口的 WinUSB 驱动。校验已有备份仅需要 Python 标准库。

先运行 factory-backup，再把音箱完全断电，按住音量＋和音量－，用 Micro-USB 数据线接回并上电。程序识别 0e8d:0003，核对 BootROM 的芯片码和开放下载配置，只加载套件内固定的只读 NAND 读取器。备份目录须为新目录。程序按 65536 个物理页保存主区和 OOB，检查每页传输 CRC 并复读跨区样本，再生成 128 MiB 逻辑镜像和带 GPT、分区摘要的 backup.json。三个文件应一起保存，内含本机 NVRAM 和用户数据。

## 维护系统写入

套件内 maintenance.itb 是配套 RAM 维护镜像。它通过 USB 网口自动接收本机安装任务，无需串口线。已有兼容维护系统的 USB 控制台也可以接手。备份结束后，当前版本需要另行进入能在该机正常启动的维护环境。从原厂 BootROM 自动交接到维护系统及全新机器冷启动仍待验收。只执行备份时，可断电后正常上电返回原系统。

    ./sl1-flash-darwin-arm64 factory-install CMCC-SL1-factory-install.zip ./SL1-before-install

电脑使用 USB 地址 192.168.77.2，维护系统使用 192.168.77.1。客户端复算全片备份，配套维护镜像核对本次发布后自动执行。使用旧维护控制台时运行屏幕显示的带 SHA-256 校验的命令。设备按名称、偏移和大小检查分区，用现场 NVRAM 匹配备份，核对原厂 A 槽、LK 和 MISC。通过后依次写 ROOTFS2、BOOTIMG2、UBOOT，并读回卷内 SquashFS 和两个原始分区。配套维护系统在读回通过后重启，主机等待 NAND 的 B 槽、安装版本和持久化状态。断电冷启动也应显示同一槽和版本。

同一版本在写 B 槽时中断，可重新进入 RAM 维护环境，从同一备份目录重试。写唯一 UBOOT 时断电需要单独从硬件维护入口恢复。在校验完成前请保持供电。其余分区中保留本机的原厂 A 槽、无线校准和用户数据。后续第一轮 B → A 双槽升级会覆盖原厂 A 槽。

## 从源码打包

先构建已签名的 SL1 A/B 固件和 bootloader-ab，然后运行 make BOARD=cmcc-sl1 factory-kit。打包主机需要 Python 3.11+ 和 cryptography 40+。原厂私有备份保存在设备持有者的目录，发布包仅包含构建产物和参考分区的哈希。只读读取器取自 duanyudan86/mt8516-speaker-firmware（MIT），此构建去掉了通用寄存器读取，并固定 NAND 几何。

设备实测范围取决于板型、原厂版本和主机 USB 驱动。历史原厂备份和模拟 NAND 可用于离线核对，六个平台的构建与各平台真机验证分别记录。

## 2026-12-10 验证记录

Apple Silicon Mac 通过 Micro-USB 从 A/B 测试机的 BROM 读取 65,536 页，已复读七个位置，并重新校验 132 MiB 原始备份和 128 MiB 逻辑备份。测试机正常断电上电后从 A 槽进入 7.3.8-ab.12。历史原厂备份与当前机器的 Wi-Fi 和蓝牙工厂记录分别逐字节一致。

原厂镜像在 QEMU 模拟 NAND 上通过三个写入和读回步骤，A 槽及 MISC 的读回摘要一致。测试客户端会拒绝已迁移机器的备份和被改过的签名包。Windows 和 Linux 的四个程序已交叉构建，USB 驱动和真机通信尚待对应主机验证。

用同机备份恢复原厂时，实机读回的 LK、BOOTIMG1、ROOTFS1、MISC 和 USRDATA 的 SHA-256 均与备份一致，BOOTIMG2 和 ROOTFS2 已逐区验证为擦除态。恢复操作保留了本机 NVRAM。维护系统重启后，Mac 从原厂无线地址连续收到三次应答并核对了 MAC。

恢复原厂后的 SL1 已通过断电冷启动。无线连接在 12:23:17 离线，14 秒后同一 MAC 重新上线。随后从发布套件解压 Apple Silicon 客户端和 `7.3.8-ab.12` 首装包，通过 Micro-USB 进入 BROM，读完 65,536 页并复读七个位置。`factory-backup-check` 复核了 132 MiB 含 OOB 的原始镜像、128 MiB 逻辑镜像、GPT 及各分区摘要。

首装包的原厂资格检查也通过了。原厂 LK、BOOTIMG1、ROOTFS1、MISC 和两个擦除态 B 槽分区均匹配参考摘要。本次 NVRAM 与恢复前的同机备份一致。本轮实机验证覆盖到写入前的检查，发布客户端从原厂状态写入并冷启动自制 B 槽仍待实测。

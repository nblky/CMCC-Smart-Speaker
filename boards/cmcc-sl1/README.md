# CMCC-SL1

CMCC-SL1 配备 MT8516、128 MiB DDR 和 128 MiB NAND。它和 CMCC-S1 从同一份 Linux 7.3.8 源码和 Buildroot 2026.02.3 构建。设备树、内核配置、Gen2 无线、两片 ES7210、扬声器 EQ、按键和单颗 RGB 灯由 SL1 板级目录维护。

## 构建

主机需要 Docker、Go、Python 3、Git、curl、shasum 和 U-Boot 工具（mkimage、dumpimage）。Docker 使用 Linux ARM64 构建器。首次构建先导入本地资源。两份清单分别固定 SL1 的无线驱动源码、音频驱动源码、无线固件及面板音效，以及 S1 的「和苗和苗」唤醒引擎和模型。

```sh
boards/cmcc-sl1/import-assets.sh /path/to/CMCC_SL1
python3 tools/import-factory-wake.py /path/to/unpacked/CMCC-S1/stock/rootfs
make -j2 firmware BOARD=cmcc-sl1 JOBS=8
(cd out/cmcc-sl1/firmware && shasum -a 256 -c SHA256SUMS)
```

驱动输入路径见 [SL1 导入脚本](import-assets.sh)，摘要见 [SL1 资源清单](assets.sha256) 和 [唤醒资源清单](../../package/cmcc-factory-wake/assets.sha256)。驱动模块与内核同时编译。无线地址和射频校准数据在启动时从每台音箱自己的 NVRAM 读取。

## 镜像

这一组镜像适用于已经安装 SL1 自制 SPL／U-Boot、从 BOOTIMG2 引导 FIT 的测试机。两个镜像配套使用。固件制作入口输出到 `out/cmcc-sl1/firmware/`。

| 文件 | 分区与内容 |
| --- | --- |
| BOOTIMG2.itb | BOOTIMG2，5.75 MiB。FIT 包含 MT8516 内核及 SL1 DTB |
| ROOTFS2.ubi | ROOTFS2，45 MiB。静态 UBI 卷 0 包含只读 SquashFS，内核从 /dev/ubiblock0_0 启动 |
| SHA256SUMS | 上述两个镜像的 SHA-256 |

USRDATA 的现有 `useradata` 卷保存 Wi-Fi、面板设置、蓝牙配对和 HA 首选项。USB NCM 管理地址为 `http://192.168.77.1/`。首次从 NAND 启动且没有 Wi-Fi 配置时，设备尝试发布 `SL1-Souds-XXXX` 热点和 Improv via BLE。可从 USB 管理页的 `#wifi` 再次选择「开启配网模式」。连接热点后打开 `http://192.168.76.1/`。HA 手机配网经由 Improv，HA Assist 语音连接经由 ESPHome 原生 API 的 TCP 6053。Sendspin 使用 TCP 8928。

S1 与 SL1 的音量键短按调节主音量，播放／暂停键短按控制播放、长按 3.5 秒切换蓝牙，麦克风键短按切换静音、长按 8 秒恢复自制固件的初始设置。长按动作在松开时执行。SL1 的重置范围为 USRDATA 中的 `cmcc-sl1-settings`。S1 中间的电话键短按唤醒、长按 6 秒配网。SL1 可通过 USB 管理页的 `#wifi` 开启配网。

## 自制引导与刷机工具

SL1 原厂的 `UBOOT` 分区存放 LK。自制启动链由 MT8516 BootROM 加载 `UBOOT-cold.gfh` 中的 SPL，SPL 初始化 DDR3-1600、展开 U-Boot v2026.01，U-Boot 再从 `BOOTIMG2` 读取 Linux FIT。旧版引导固定启动 B 槽。双槽网页升级需按下节迁移一次。

在仓库根目录运行下列命令。引导与工具各有独立的 Docker 构建目标，首次构建会下载并校验上游源码。

```sh
make bootloader flash-tools BOARD=cmcc-sl1
make verify-bootloader BOARD=cmcc-sl1
```

| 生成文件 | 用途 |
| --- | --- |
| `out/cmcc-sl1/bootloader/UBOOT-cold.gfh` | 完整的 SL1 冷启动引导，185,941 字节，对应起点 `0xc0000`、长度 `0x80000` 的 `UBOOT` 分区 |
| `out/cmcc-sl1/bootloader/u-boot-cmcc-sl1.bin` | SPL 解压后执行的第二阶段，用于开发和对照 |
| `out/cmcc-sl1/tools/sl1-flash-tools-arm64.tar.gz` | 供设备端 ARM64 维护 Linux 使用的静态 mtd-utils 2.2.1，内含工具校验清单 |

`verify-bootloader` 按旧 SL1 测试机四核冷启动归档核对完整 GFH 和第二阶段。GFH 补 `0xff` 至主引导分区长度后的 SHA-256 为 `b587d3378bc966ca3f6f14df83e257a400f791c850bdc2af3a882bb90de82538`，与旧机 12 月 7 日的 NAND 读回一致。[冷启动实测记录](docs/2026-12-03_全片镜像与U-Boot.md#四核冷启动) · [镜像基线](bootloader/cold-boot.sha256) · [上游版本与校验值](bootloader/sources.lock)

旧 SL1 工程在从 RAM 运行的维护 Linux 中刷写。工具包中的 `flash_erase`、`nandwrite`、`nanddump` 负责原始 NAND 分区的擦除、写入和读回。`ubiformat` 负责写入已脱离 UBI 的系统分区，其他 UBI 工具负责附着、检查和挂载所需的块设备。普通系统的设备树对引导及系统分区使用只读标记。维护时按目标机报告的分区名称、起点和长度核对，旧实验脚本中的 MTD 编号和旧机镜像摘要仅适用于对应实验。

原厂首装候选工具提供 BROM 全片备份、备份复核，以及进入 RAM 维护 Linux 后的三分区写入。原厂机从 BROM 自动转入维护环境和首次 NAND 冷启动仍待验收。构建、主机依赖和使用步骤见[原厂首装说明](factory/README.md)。当前自制 U-Boot 使用 Fastboot 做 RAM 调试，构建配置关闭了 Fastboot 分区刷写。工具目录中的 `verify_boot_nand.py` 可离线校验旧测试机的原厂 NAND 转储，使用 Python 3 与 bchlib，分区摘要见[原厂测试机基线](baseline/partitions.json)。

## A/B 网页升级

A 槽对应 `BOOTIMG1` 和 `ROOTFS1`，B 槽对应 `BOOTIMG2` 和 `ROOTFS2`。两槽共用本机 `USRDATA` 设置。升级包包含内核 FIT（含设备树）和 SquashFS 根文件系统。

```sh
make bootloader-ab web-upgrade BOARD=cmcc-sl1 SL1_VERSION=7.3.8-ab.3
(cd app/webui && go run ./cmd/cmcc-s1-upgrade verify-sl1 \
    ../../.cache/cmcc-sl1-upgrade-key/public \
    ../../out/cmcc-sl1/firmware/CMCC-SL1-ab-update.tar.gz)
```

构建脚本首次在 `.cache/cmcc-sl1-upgrade-key/` 创建本地 Ed25519 密钥对，并将公钥装入系统。后续发布应使用同一对密钥。保管并单独备份私钥。可通过 `SL1_KEY_DIR` 指定密钥目录。使用另一对密钥构建首装系统时，设备之后会接受相应新密钥签发的包。

### 从固定 B 槽迁移

1. 在本机 RAM 维护 Linux 下核对 NAND 分区名、几何、坏块和同机备份，包括 `UBOOT`、`MISC`、两个槽和本机设置。核对首次迁移设备的 `MISC` 后 384 KiB 全部为擦除态。原厂备份中的首个 128 KiB 块含 LK 的 `lastboot / use A / use B / current`，该块由原厂保留。[原厂记录](docs/2026-12-03_全片镜像与U-Boot.md#原厂-misc-启动标记)
2. 使用维护 Linux 的 NAND 工具，把本次构建的 `firmware/ROOTFS2.ubi` 写入已脱离 UBI 的 `ROOTFS2`，把 `firmware/BOOTIMG2.itb` 写入 `BOOTIMG2`。读回核对 FIT 和 UBI 卷内 SquashFS。旧引导也能启动这套 B 槽镜像，可以先重启验证 Web 和设置。
3. 回到 RAM 维护 Linux，将 `bootloader-ab/UBOOT-cold.gfh` 写入 `UBOOT` 并读回核对。该文件内含 SPL 和双槽 U-Boot。冷启动后打开 `http://192.168.77.1/#system`，应显示 NAND 系统、B 槽、当前版本、持久化设置，并允许上传签名包。换引导这一步需要稳定供电，引导分区本身只有一份。前两项镜像和引导的路径均相对于 `out/cmcc-sl1/`。

### 用电脑升级已安装 A/B 引导的 SL1

运行 `make BOARD=cmcc-sl1 host-flasher` 可在 `out/cmcc-sl1/host-flasher/` 生成六个命令行程序和 SHA-256 清单。Windows、Linux、macOS 各有 amd64（x86_64）和 arm64 版本。电脑通过操作系统的 USB 网络接口或已授权的 Wi-Fi 管理接口连接音箱。使用示例以 Apple Silicon Mac 为例。

```sh
cd out/cmcc-sl1/host-flasher
./sl1-flash-darwin-arm64 status
./sl1-flash-darwin-arm64 check ../firmware/CMCC-SL1-ab-update.tar.gz
./sl1-flash-darwin-arm64 install ../firmware/CMCC-SL1-ab-update.tar.gz
```

默认管理地址为 `http://192.168.77.1`。通过 Wi-Fi 连接时，在子命令前加 `-addr http://音箱IP`。设备要求登录时，从环境变量 `SL1_WEB_PASSWORD` 读取网页密码。`check` 在设备端校验包的型号、签名和镜像摘要。`install` 完成校验、写备用槽、读回、重启，并检查新槽、版本及健康确认。原厂 LK 首装所需的维护引导见上节。

### 从网页更新内核与系统

在 `#system → 固件升级` 选择 `CMCC-SL1-ab-update.tar.gz` 并点击「上传并校验」。核对版本后点击「确认安装并重启」。设备的 `USRDATA` 约 19 MiB，浏览器会自动发送同一个文件两次。第一次完整验证型号、签名和两份镜像的 SHA-256，第二次流式写备用槽并读回校验。传输中断后重新校验并安装即可。第一次 B → A 会覆盖 A 槽中的原厂系统，下一次从 A 更新 B。每次重启后可到同一页面查看实际启动槽和版本。

双槽 U-Boot 使用 `MISC` 后三个 128 KiB 擦除块，即 Linux 的 `SL1-BOOTCTRL`。前两个块轮流保存带代数和 CRC 的已确认槽，最后一个块保存一次性试启动。首次安装先记录可工作的 B 槽，两份待更新镜像均校验成功后才登记试启动。U-Boot 消耗并读回一次性标记后启动候选槽并开启硬件看门狗。候选 Linux 核对根卷、持久化设置和 Web 服务后确认新槽。试启动在确认前复位，下次选回上次确认的槽。遇到有效 A/B 记录的机器应按记录选槽，重新迁移前需核对实际槽状态。

## 声音与定位

两款音箱共用 Web、ESPHome、Sendspin、「和苗和苗」和声学算法。SL1 以 16 kHz 一次采集八路 PCM，前六路是麦克风，末两路用作播放参考。音乐播放率为 44.1 kHz。在 `#voice` 选定机身正面，先从正前方约半米处说两秒，再从右侧重复测量。网页以校准的正前方为 0°，顺时针增加，显示六路 dBFS。校准数据随本机设置保存。SL1 的 RGB 状态灯与 S1 的 12 段灯环分别控制。

## 验证

```sh
(cd app/webui && go test ./...)
make verify-firmware verify-ab BOARD=cmcc-sl1
```

第二项需要 qemu-system-aarch64。它在 QEMU 中模拟 BOOTIMG2 与 ROOTFS2 两个 NAND 分区，使用生成的 ARM64 刷机工具擦写并读回比对 FIT，再写入 ROOTFS2、重新附着 UBI、挂载 SquashFS。随后运行镜像中的 ARM64 服务程序和 ARM32 唤醒引擎并请求 Web 页面。模拟环境还用虚拟音频输入启动语音助手，通过网页 API 检查 ESPHome 和 Sendspin 的监听状态。六麦校准、播放回采、真人唤醒、Wi-Fi／蓝牙及 HA 手机配网需要在 SL1 上分别验收。

先构建网页升级包再运行 `verify-ab`。此目标对生产选槽代码和实际 DTB 检查试启动、回退和活动槽保护，并用 QEMU、模拟 NAND、实际 Web 程序验证 A → B、B → A、传输中断和健康确认。QEMU 中的看门狗接口用测试文件代替。

### 2026-12-10 实机验收

测试机使用双槽引导，通过 Micro-USB 完成签名包的 B → A 和 A → B 安装。两个方向均由管理接口读回当前槽、持久化状态和升级就绪状态。A 槽在早一轮验证中通过断电冷启动。最终 A、B 两槽均为 `7.3.8-ab.3`，正常断电重接后从 NAND 的 B 槽启动，管理页报告 `7.3.8-cmcc-sl1`、`settingsPersistent=true` 和 `installReady=true`。

实机回退试验从已确认的 A 槽更新 B。测试系统仅在设备树显示 B 槽且处于试启动时枚举为 `SL1 rollback test B`，不提交健康确认。Mac 在 08:52:03 识别到该 USB 设备，08:52:47 观察到它断开，08:53:17 从重新上线的管理页读到已确认的 A 槽。全程保持供电。随后用相同的网页接口将正式版装回 B 槽。

`7.3.8-ab.3` 修正了两处实机问题。SL1 原厂设备树的看门狗中断为 SPI 198 下降沿，继承 SoC 的低电平触发会在内核启动时引发连续预超时中断。旧版网页升级程序把块编号传给要求字节偏移的 `flash_erase`，在下一次升级时可能擦掉 A 槽确认记录。当前实现对同一条记录使用相同的擦除和写入偏移，模拟 NAND 测试会逐页检查两份确认记录是否保留。

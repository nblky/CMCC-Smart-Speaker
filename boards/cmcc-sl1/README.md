# CMCC-SL1

CMCC-SL1 配备 MT8516、128 MiB DDR 和 128 MiB NAND。它和 CMCC-S1 从同一份 Linux 7.3.8 源码和 Buildroot 2026.02.3 构建。设备树、内核配置、Gen2 无线、两片 ES7210、扬声器 EQ、按键和单颗 RGB 灯由 SL1 板级目录维护。

## 构建

主机需要 Docker、Python 3、Git、curl、shasum 和 U-Boot 工具（mkimage、dumpimage）。Docker 使用 Linux ARM64 构建器。首次构建先导入本地资源。两份清单分别固定 SL1 的无线驱动源码、音频驱动源码、无线固件及面板音效，以及 S1 的「和苗和苗」唤醒引擎和模型。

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

USRDATA 的现有 `useradata` 卷保存 Wi-Fi、面板设置、蓝牙配对和 HA 首选项。USB NCM 管理地址为 `http://192.168.77.1/`。首次从 NAND 启动且没有 Wi-Fi 配置时，设备尝试发布 `XiaoYan-XXXX` 热点和 Improv via BLE。可从 USB 管理页的 `#wifi` 再次选择「开启配网模式」。连接热点后打开 `http://192.168.76.1/`。HA 手机配网经由 Improv，HA Assist 语音连接经由 ESPHome 原生 API 的 TCP 6053。Sendspin 使用 TCP 8928。

## 自制引导与刷机工具

SL1 原厂的 `UBOOT` 分区存放 LK。自制启动链由 MT8516 BootROM 加载 `UBOOT-cold.gfh` 中的 SPL，SPL 初始化 DDR3-1600、展开 U-Boot v2026.01，U-Boot 再从 `BOOTIMG2` 读取 Linux FIT。已有这版引导的机器更新内核和系统时只需要前面的两个系统镜像。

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

原厂 LK 机器经 Micro-USB 首装自制引导和整套 Buildroot 的主机端安装流程仍待集成和实机验收。当前自制 U-Boot 使用 Fastboot 做 RAM 调试，构建配置关闭了 Fastboot 分区刷写。工具目录中的 `verify_boot_nand.py` 可离线校验旧测试机的原厂 NAND 转储，使用 Python 3 与 bchlib，分区摘要见[原厂测试机基线](baseline/partitions.json)。

## 声音与定位

两款音箱共用 Web、ESPHome、Sendspin、「和苗和苗」和声学算法。SL1 以 16 kHz 一次采集八路 PCM，前六路是麦克风，末两路用作播放参考。音乐播放率为 44.1 kHz。在 `#voice` 选定机身正面，先从正前方约半米处说两秒，再从右侧重复测量。网页以校准的正前方为 0°，顺时针增加，显示六路 dBFS。校准数据随本机设置保存。SL1 的 RGB 状态灯与 S1 的 12 段灯环分别控制。

## 验证

```sh
(cd app/webui && go test ./...)
make verify-firmware BOARD=cmcc-sl1
```

第二项需要 qemu-system-aarch64。它在 QEMU 中模拟 BOOTIMG2 与 ROOTFS2 两个 NAND 分区，使用生成的 ARM64 刷机工具擦写并读回比对 FIT，再写入 ROOTFS2、重新附着 UBI、挂载 SquashFS。随后运行镜像中的 ARM64 服务程序和 ARM32 唤醒引擎并请求 Web 页面。模拟环境还用虚拟音频输入启动语音助手，通过网页 API 检查 ESPHome 和 Sendspin 的监听状态。实机冷启动、六麦校准、播放回采、真人唤醒、Wi-Fi／蓝牙及 HA 手机配网需要在 SL1 上分别验收。

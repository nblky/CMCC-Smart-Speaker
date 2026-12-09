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

## 声音与定位

两款音箱共用 Web、ESPHome、Sendspin、「和苗和苗」和声学算法。SL1 以 16 kHz 一次采集八路 PCM，前六路是麦克风，末两路用作播放参考。音乐播放率为 44.1 kHz。在 `#voice` 选定机身正面，先从正前方约半米处说两秒，再从右侧重复测量。网页以校准的正前方为 0°，顺时针增加，显示六路 dBFS。校准数据随本机设置保存。SL1 的 RGB 状态灯与 S1 的 12 段灯环分别控制。

## 验证

```sh
(cd app/webui && go test ./...)
make verify-firmware BOARD=cmcc-sl1
```

第二项需要 qemu-system-aarch64。它用测试内核模拟 45 MiB NAND，把生成的 ROOTFS2 写入模拟分区、挂载 UBI 和 SquashFS，运行镜像中的 ARM64 服务程序和 ARM32 唤醒引擎并请求 Web 页面。模拟环境还用虚拟音频输入启动语音助手，通过网页 API 检查 ESPHome 和 Sendspin 的监听状态。实机冷启动、六麦校准、播放回采、真人唤醒、Wi-Fi／蓝牙及 HA 手机配网需要在 SL1 上分别验收。

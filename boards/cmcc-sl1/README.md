# CMCC-SL1

CMCC-SL1 配备 MT8516、128 MiB DDR 和 128 MiB NAND。它和 CMCC-S1 从同一份 Linux 7.3.8 源码和 Buildroot 2026.02.3 构建。设备树、内核配置、Gen2 无线、两片 ES7210、扬声器 EQ、按键和单颗 RGB 灯由 SL1 板级目录维护。[返回项目首页](../../README.md)

## 构建

主机需要 Docker、Go、Python 3、Git、curl、shasum、`dtc` 和 FIT 镜像工具（`mkimage`、`dumpimage`）。Docker 使用 Linux ARM64 构建器。首次构建先从仓库根目录导入本地资源。两份清单分别固定 SL1 的无线驱动源码、音频驱动源码、无线固件及面板音效，以及 S1 的「和苗和苗」唤醒引擎和模型。

```sh
boards/cmcc-sl1/import-assets.sh /path/to/CMCC_SL1
python3 tools/import-factory-wake.py /path/to/unpacked/CMCC-S1/stock/rootfs
make -j2 firmware BOARD=cmcc-sl1 JOBS=8
(cd out/cmcc-sl1/firmware && shasum -a 256 -c SHA256SUMS)
```

驱动输入路径见 [SL1 导入脚本](import-assets.sh)，摘要见 [SL1 资源清单](assets.sha256) 和 [唤醒资源清单](../../package/cmcc-factory-wake/assets.sha256)。驱动模块与内核同时编译。无线地址和射频校准数据在启动时从每台音箱自己的 NVRAM 读取。

`import-assets.sh` 接受原 SL1 工程目录，其中 `work/bsp-ref/` 存放 Linux 4.4.22 Git 源码和 `lidar-b4632ac.tar.gz`，`private/wifi-stock/` 存放解包后的无线固件，`work/sl1-web-startup/` 提供面板提示音。已有整理好的资源时，也可按清单将 `gen2.tar`、`lidar-b4632ac.tar.gz`、`firmware/` 和 `sounds/` 放入 `.cache/sl1-bsp/`。完成 S1 唤醒资源导入后，运行 `make BOARD=cmcc-sl1 sl1-check-inputs` 校验两组文件。

## 镜像

固件制作入口输出到 `out/cmcc-sl1/firmware/`，包括配套的内核 FIT 和系统 UBI 镜像。原厂机需要先从独立引导工程安装支持双槽启动的 U-Boot。这里的网页包适用于已完成 A/B 迁移的设备。

| 文件 | 分区与内容 |
| --- | --- |
| BOOTIMG2.itb | BOOTIMG2，5.75 MiB。FIT 包含 MT8516 内核及 SL1 DTB |
| ROOTFS2.ubi | ROOTFS2，45 MiB。静态 UBI 卷 0 包含只读 SquashFS，内核从 /dev/ubiblock0_0 启动 |
| SHA256SUMS | 上述两个镜像的 SHA-256 |
| CMCC-SL1-ab-update.tar.gz | 由 `web-upgrade` 生成的签名网页升级包 |

USRDATA 的现有 `useradata` 卷保存 Wi-Fi、面板设置、蓝牙配对和 HA 首选项。USB NCM 管理地址为 [192.168.77.1](http://192.168.77.1/)。首次从 NAND 启动且没有 Wi-Fi 配置时，设备尝试发布 `SL1-Souds-XXXX` 热点和 Improv via BLE。进入 `#system` 可开关配网模式。连接热点后打开[配网页](http://192.168.76.1/)。HA Assist 语音连接使用 ESPHome 原生 API 的 TCP 6053，Sendspin 使用 TCP 8928。

音量键短按调节主音量。播放／暂停键短按控制播放，长按 3.5 秒并松开切换蓝牙。静音／休眠键短按切换麦克风静音，长按 6 秒并松开进入配网。热点与 Improv via BLE 共用 10 分钟配网窗口。在 Home Assistant 手机 App 的「设置 → 设备与服务」查看新发现的 `SL1-Souds-XXXX`，提交 2.4 GHz Wi-Fi 凭据。[Home Assistant 配网说明](https://www.home-assistant.io/integrations/improv_ble/)

## A/B 网页升级

A 槽对应 `BOOTIMG1` 和 `ROOTFS1`，B 槽对应 `BOOTIMG2` 和 `ROOTFS2`。两槽共用本机 `USRDATA` 设置。升级包包含内核 FIT（含设备树）和 SquashFS 根文件系统。设备需已安装兼容的 A/B 引导。

```sh
make BOARD=cmcc-sl1 SL1_VERSION=7.3.8-ab.13 web-upgrade
(cd app/webui && go run ./cmd/cmcc-s1-upgrade verify-sl1 \
    ../../.cache/cmcc-sl1-upgrade-key/public \
    ../../out/cmcc-sl1/firmware/CMCC-SL1-ab-update.tar.gz)
```

构建脚本首次在 `.cache/cmcc-sl1-upgrade-key/` 创建本地 Ed25519 密钥对，并将公钥装入系统。后续发布应使用同一对密钥。保管并单独备份私钥。可通过 `SL1_KEY_DIR` 指定密钥目录。升级包的签名必须与设备已安装系统内的公钥匹配。

### 从网页更新内核与系统

在 `#system → 固件升级` 选择 `CMCC-SL1-ab-update.tar.gz` 并点击「上传并校验」。核对版本后点击「确认安装并重启」。设备的 `USRDATA` 约 19 MiB，浏览器会自动发送同一个文件两次。第一次完整验证型号、签名和两份镜像的 SHA-256，第二次流式写备用槽并读回校验。传输中断后重新校验并安装即可。第一次 B → A 会覆盖 A 槽中的原厂系统，下一次从 A 更新 B。每次重启后可到同一页面查看实际启动槽和版本。

双槽 U-Boot 使用 `MISC` 后三个 128 KiB 擦除块，即 Linux 的 `SL1-BOOTCTRL`。前两个块轮流保存带代数和 CRC 的已确认槽，最后一个块保存一次性试启动。首次从 B 升级时先记录可工作的 B 槽，两份待更新镜像均校验成功后才登记试启动。U-Boot 消耗并读回一次性标记后启动候选槽并开启硬件看门狗。候选 Linux 核对根卷、持久化设置和 Web 服务后确认新槽。试启动在确认前复位，下次选回上次确认的槽。

## 声音与定位

两款音箱共用 Web、ESPHome、Sendspin、「和苗和苗」和声学算法。SL1 以 16 kHz 一次采集八路 PCM，前六路是麦克风，末两路用作播放参考。音乐播放率为 44.1 kHz。在 `#voice` 选定机身正面，先从正前方约半米处说两秒，再从右侧重复测量。网页以校准的正前方为 0°，顺时针增加，显示六路 dBFS。校准数据随本机设置保存。SL1 的 RGB 状态灯与 S1 的 12 段灯环分别控制。

## 验证

```sh
(cd app/webui && go test ./...)
make verify-firmware verify-ab BOARD=cmcc-sl1
```

第二项需要 qemu-system-aarch64。它在 QEMU 中模拟 BOOTIMG2 与 ROOTFS2 两个 NAND 分区，用 ARM64 mtd-utils 擦写并读回比对 FIT，再写入 ROOTFS2、重新附着 UBI、挂载 SquashFS。随后运行镜像中的 ARM64 服务程序和 ARM32 唤醒引擎并请求 Web 页面。模拟环境还用虚拟音频输入启动语音助手，通过网页 API 检查 ESPHome 和 Sendspin 的监听状态。六麦校准、播放回采、真人唤醒、Wi-Fi／蓝牙及 HA 手机配网需要在 SL1 上分别验收。

先构建网页升级包再运行 `verify-ab`。此目标用 QEMU、模拟 NAND 和镜像内的 Web 服务验证 A → B、B → A、活动槽保护、传输中断和健康确认。QEMU 中的看门狗接口用测试文件代替。

### 2026-12-10 实机验收

测试机使用双槽引导，通过 Micro-USB 完成签名包的 B → A 和 A → B 安装。两个方向均由管理接口读回当前槽、持久化状态和升级就绪状态。A 槽在早一轮验证中通过断电冷启动。最终 A、B 两槽均为 `7.3.8-ab.3`，正常断电重接后从 NAND 的 B 槽启动，管理页报告 `7.3.8-cmcc-sl1`、`settingsPersistent=true` 和 `installReady=true`。

实机回退试验从已确认的 A 槽更新 B。测试系统仅在设备树显示 B 槽且处于试启动时枚举为 `SL1 rollback test B`，不提交健康确认。Mac 在 08:52:03 识别到该 USB 设备，08:52:47 观察到它断开，08:53:17 从重新上线的管理页读到已确认的 A 槽。全程保持供电。随后用相同的网页接口将正式版装回 B 槽。

`7.3.8-ab.3` 修正了两处实机问题。SL1 原厂设备树的看门狗中断为 SPI 198 下降沿，继承 SoC 的低电平触发会在内核启动时引发连续预超时中断。旧版网页升级程序把块编号传给要求字节偏移的 `flash_erase`，在下一次升级时可能擦掉 A 槽确认记录。当前实现对同一条记录使用相同的擦除和写入偏移，模拟 NAND 测试会逐页检查两份确认记录是否保留。

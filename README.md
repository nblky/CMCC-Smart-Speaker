# CMCC Smart Speaker

为 CMCC-S1、CMCC-SL1 和 CMCC-MINI S1I 构建 Linux 智能音箱固件。三款设备共用 Web 管理页、无线配网、蓝牙音频、AirPlay 和 DLNA。构建时用 `BOARD` 选择型号，设备树、声卡、灯光和升级流程随板型切换。

**`dev-rust` 分支**提供 [CMCC Speaker OS · S1 开发镜像](boards/cmcc-s1/speaker-os/README.md)。运行 `make BOARD=cmcc-s1 speaker-os-upgrade` 构建 Linux 7.3.10、[Rust 板控与原生 ALSA 混音器](services/cmcc-sserverd/README.md)、Go 内嵌管理页、ESPHome 2026.12.1 语音卫星和 [sherpa-onnx 本地唤醒](services/cmcc-kws/README.md)。第十六版已在一台 S1 上[从 RAM 静音启动并返回原系统](docs/s1-rust/trial-20261220.md)。下文普通 `firmware`、`release` 和其他型号沿用原有构建入口。

重构范围、业务流程和交接步骤见 [S1 工程手册](docs/s1-rust/README.md)。前端对接可查阅[接口设计](docs/s1-rust/interfaces.md)和[已实现的 OpenAPI 契约](docs/s1-rust/openapi.json)。

## 选择设备

| 型号与板级指南 | `BOARD` | 处理器 | 麦克风与灯光 | 本地唤醒词 | USB 管理页 |
| --- | --- | --- | --- | --- | --- |
| [CMCC-S1](boards/cmcc-s1/README.md) | `cmcc-s1` | Amlogic A113X · ARM64 | 四麦，12 颗独立 RGB 灯 | 和苗和苗 | [192.168.78.1](http://192.168.78.1/) |
| [CMCC-SL1](boards/cmcc-sl1/README.md) | `cmcc-sl1` | MediaTek MT8516 · ARM64 | 六麦，单颗 RGB 灯 | 和苗和苗 | [192.168.77.1](http://192.168.77.1/) |
| [CMCC-MINI S1I](boards/mini-s1/README.md) | `cmcc-mini-s1i` | 君正 X1830 · MIPS32 小端 | 四麦，单区 RGB 灯环 | 小度小度 | [192.168.78.1](http://192.168.78.1/) |

**原厂设备首次安装**请先备份本机分区，再按上表的板级指南准备引导和安装镜像。**旧版项目固件**请先看[过渡指南](docs/transition.md)，不要直接上传新版普通包。**已完成过渡或新版首刷**的设备可在「系统 → 固件升级」安装同型号的普通包，包括自行编译的包。

## 配网与管理

首次启动没有已保存的无线网络时，音箱会尝试开启配网。默认名称是 `型号-功能-无线 MAC 末四位`，型号取 `S1`、`SL1` 或 `MINI-S1I`。例如同一台 S1 会显示为 `S1-Speaker-9657`（蓝牙和配网）、`S1-AirPlay-9657`、`S1-DLNA-9657`。读不到有效无线地址时不拼假后缀。手动设置的名称优先。

1. 手机连接音箱热点，打开[配网页](http://192.168.76.1/)，选择 2.4 GHz Wi-Fi。隐藏网络可手动填写 SSID。
2. 提交后保留配网页，让手机回到同一无线网络。浏览器通过 mDNS 获取并显示音箱的 IPv4 地址。也可以用 Micro-USB 数据线连接电脑，通过上表的管理页查看 `#wifi`。
3. 需要再次配网时，在 `#system` 打开或关闭「配网模式」。也可以长按电话键 6 秒后松开，SL1 使用麦克风静音键。配网窗口持续 10 分钟。

手机也可在 Home Assistant App 的「设置 → 设备与服务」选择附近的 Improv via BLE 设备提交 Wi-Fi 信息。三款设备均提供蓝牙配网。S1 和 SL1 默认还可接入 ESPHome 语音卫星与 Music Assistant 的 Sendspin 播放器。CMCC-MINI S1I 默认固件提供本地唤醒，ESPHome 语音和 Sendspin 仍处于实验阶段。[Home Assistant 接入与联调](docs/home-assistant.md)

正常系统的 Micro-USB 网口默认使用 CDC NCM，电脑自动获取地址。CMCC Speaker OS 在 `s1rust.18` 恢复 Go 管理页。Wi-Fi 默认免密，可在「安全 → 网页登录」设置 6–12 位数字 PIN。USB 直连始终免 PIN。局域网内能访问管理页的人在免密状态下可以更改配置和安装升级包，请仅在可信网络使用。配网热点开关在「Wi-Fi」，SSH 公钥管理在「安全」。普通固件沿用原有管理策略。

## 播放与声音

| 功能 | 用法 |
| --- | --- |
| 蓝牙、AirPlay、DLNA | 从手机或电脑选择音箱名称。长按播放／暂停键 3.5 秒后松开可开关蓝牙。DLNA 接收器支持 HTTP 和 HTTPS，包含 MP3、FLAC、APE、AAC、M4A 和 WAV 解码组件。网络播放缓冲目标为 5 秒，顺序传输的 APE 支持播放和暂停。 |
| 音乐 `#music` | 收听在线电台，或通过应用内的 NFS / SMB 客户端读取 NAS 曲库。共享地址可填 `nfs://192.168.1.10/export` 或 `smb://192.168.1.10/share`，音乐子目录另填 `Music`。 |
| 声音 `#sound` | 调节 0–100 主音量、十段均衡器及开机、操作和唤醒提示音。三款音箱均为单扬声器。 |
| 语音 `#voice` | 查看麦克风电平和声源方向。先暂停音乐，再按页面提示分别做房间扫频与麦克风方位校准。 |
| 灯光 `#ring` | 设置待机、启动和音乐灯效。音量反馈按机型使用亮灯数量或亮度。 |

## 从源码构建

本仓库是 Buildroot 外部树。三板共用 Buildroot `2026.02.3` 和 Linux `7.3.8` 的[源码锁定清单](tools/sources.lock)。系统版本由 [VERSION](VERSION) 管理，和实际内核版本分开显示。先按下方机型导入本地依赖，再从仓库根目录构建：

```sh
make list-boards
make BOARD=cmcc-s1 defconfig                  # 查看合成配置
make -j2 JOBS=6 BOARD=cmcc-sl1 firmware       # 单板基础镜像
make -j2 JOBS=6 BOARD=cmcc-mini-s1i release   # 单板升级包、验包及 SHA256SUMS
make -j2 JOBS=6 firmware-all                 # 三板基础镜像
make -j2 JOBS=6 release-all                  # 三板开发版升级包
make -j2 JOBS=6 PROFILE=stable release-all   # 三板精简调试配置的候选包
```

`PROFILE=dev` 默认输出 `out/<BOARD>/`；`stable` 输出 `out/stable/<BOARD>/`。发布目标只在本地生成 `release/<系统版本>/`，不会上传、刷机或生成适用于所有设备的通刷包。已有包可用同一 `BOARD` 和 `PROFILE` 执行 `make verify-package`。同一型号复用 Buildroot 计算缓存，不要同时构建两个配置。`stable` 只是编译配置，不代表实机验收通过。

设备出错时先用 USB 管理页的「调试」保存现场或下载报告。详见[分区、日志与故障诊断](docs/diagnostics.md)。

- 主机需要 Git、GNU Make、Docker、Python 3、Go 1.22 或更高版本、`curl` 和 `shasum`。保留 Git 文件的执行权限与符号链接。
- 内核和 ARM64 根文件系统使用 `linux/arm64` 容器。CMCC-MINI S1I 根文件系统与 S1 的 Amlogic 打包使用 `linux/amd64` 容器。跨架构构建时，Docker 需要能运行对应平台的镜像。
- 原厂唤醒库、模型及 SL1 板级资源由本地导入。脚本按清单校验 SHA-256。首次下载依赖需要联网，后续构建复用 `.cache/` 和各板的 Docker 卷。

### CMCC-S1

从原厂 `system` 解包得到包含 `usr/lib` 和 `etc/sai_swos` 的根目录。网页包需要 `fdtput`；仅制作完整 USB 安装包时还需原厂引导组件和 Amlogic 打包器。[S1 完整打包步骤](boards/cmcc-s1/README.md)

```sh
python3 tools/import-factory-wake.py /path/to/s1-rootfs
make -j2 BOARD=cmcc-s1 JOBS=8 rootfs kernel
```

### CMCC-SL1

SL1 使用 S1 的唤醒资源，另需 SL1 的 Gen2 驱动、无线固件和提示音。主机还需 `mkimage`、`dumpimage` 和 `dtc`。导入脚本要求的工作目录结构及手动准备方法见 [SL1 构建指南](boards/cmcc-sl1/README.md)。

```sh
python3 tools/import-factory-wake.py /path/to/s1-rootfs
boards/cmcc-sl1/import-assets.sh /path/to/CMCC_SL1
make BOARD=cmcc-sl1 JOBS=8 web-upgrade
```

### CMCC-MINI S1I

从本型号原厂 `system` 导入 MIPS 唤醒库和模型。只需检查硬件时，可直接运行 `make BOARD=cmcc-mini-s1i ram-image` 构建 BusyBox 诊断镜像。首刷工具另需原机 U-Boot 备份。[macOS 首刷](boards/mini-s1/installer/README.md) · [Windows 首刷](boards/mini-s1/installer/Windows.md)

```sh
boards/mini-s1/wake/import.sh /path/to/mini-s1-rootfs
make BOARD=cmcc-mini-s1i JOBS=8 web-upgrade
```

## 网页升级包

| 型号 | 普通升级包相对路径 | 安装方式 |
| --- | --- | --- |
| S1 | `out/cmcc-s1/recovery-upgrade/CMCC-S1-web-upgrade.tar.gz` | 独立 Recovery 写入 `system` 和 `boot`。网页包不会替换 Recovery。 |
| SL1 | `out/cmcc-sl1/firmware/CMCC-SL1-ab-update.tar.gz` | 需要兼容 A/B 的 U-Boot。写入备用槽，试启动后由系统确认。 |
| CMCC-MINI S1I | `out/cmcc-mini-s1i/nand-candidate/CMCC-MINI-S1I-web-upgrade.tar.gz` | Recovery 写入 `system` 和 `kernel`。空间不足时按页面提示通过 USB 再上传同一个包。 |

**升级策略**：普通包只校验型号、格式、分区兼容性和完整性，不要求发布者密钥。SHA-256 不能证明来源，请只安装可信固件。旧签名系统可使用 `*-from-legacy.tar.gz`，SL1 保留 A/B 试启动，S1 和 MINI S1I 另通过 USB 更新独立 Recovery。S1 新增[机内迁移测试包](docs/s1-migration.md)，允许在过渡系统通过 Web 或 SSH 确认更新 Recovery。过渡后需重新配网、配对和配置服务；新版之间升级保留新设置。参见[过渡包与 USB 工具](docs/transition.md)和[格式说明](docs/整合方案.md#升级校验)。

## 开发与来源

| 入口 | 内容 |
| --- | --- |
| [Makefile](Makefile) · [configs](configs/) | 选择板型，加载对应的 Buildroot 配置与构建目标 |
| [boards/common](boards/common/) · [boards](boards/) | 共用启动服务、补丁，以及各板的内核、设备树、根文件系统和镜像工具 |
| [app/webui](app/webui/README.md) · [app/factory-wake](app/factory-wake/) | Go 管理服务、前端、声学处理与 ARM32 唤醒程序 |
| [package](package/) · [tools](tools/) | Buildroot 软件包、依赖校验、Docker 构建器与离线测试 |
| [整合方案](docs/整合方案.md) | 构建文件职责、公共命名、补丁范围和升级校验 |
| [原机样本](factory-firmware/README.md) | 三款原厂分区的来源、导入和校验；原始镜像仅在本地保存 |

在根目录执行 `sh tools/test-shared-layout.sh` 检查三板默认名、共享路径和配置片段。在 `app/webui` 目录执行 `go test ./...` 检查管理服务、声学处理和升级工具。语音协议测试和家庭语音实验见 [HA 开发说明](docs/home-assistant.md)。

Web 界面基于 [lidar-mainline](https://github.com/LeagueRaINi/lidar-mainline)，语音与音乐接收使用 [voice-music-assistant](https://github.com/nblky/voice-music-assistant) 和 [sendspin-cpp](https://github.com/Sendspin/sendspin-cpp)。AirPlay 与 DLNA 分别基于 [Shairport Sync](https://github.com/mikebrady/shairport-sync) 和 [GMediaRender](https://github.com/hzeller/gmrender-resurrect)。各组件的许可与版权信息见对应源码、软件包定义及 [Web 许可文件](app/webui/COPYING)。

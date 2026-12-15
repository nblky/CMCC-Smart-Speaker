# CMCC Smart Speaker

为 CMCC-S1、CMCC-SL1 和 MINI-S1 构建 Linux 智能音箱固件。三款设备共用 Web 管理页、无线配网、蓝牙音频、AirPlay 和 DLNA。构建时用 `BOARD` 选择型号，设备树、声卡、灯光和升级流程随板型切换。

## 选择设备

| 型号与板级指南 | `BOARD` | 处理器 | 麦克风与灯光 | 本地唤醒词 | USB 管理页 |
| --- | --- | --- | --- | --- | --- |
| [CMCC-S1](boards/cmcc-s1/README.md) | `cmcc-s1` | Amlogic A113X · ARM64 | 四麦，12 颗独立 RGB 灯 | 和苗和苗 | [192.168.78.1](http://192.168.78.1/) |
| [CMCC-SL1](boards/cmcc-sl1/README.md) | `cmcc-sl1` | MediaTek MT8516 · ARM64 | 六麦，单颗 RGB 灯 | 和苗和苗 | [192.168.77.1](http://192.168.77.1/) |
| [MINI-S1](boards/mini-s1/README.md) | `mini-s1` | 君正 X1830 · MIPS32 小端 | 四麦，单区 RGB 灯环 | 小度小度 | [192.168.78.1](http://192.168.78.1/) |

**原厂设备首次安装**请先备份本机分区，再按上表的板级指南准备引导和安装镜像。**已安装本项目固件**的设备可在「系统 → 固件升级」上传对应型号的签名包。三款设备的分区布局、安装镜像和签名密钥各自独立。

## 配网与管理

首次启动没有已保存的无线网络时，音箱会尝试开启配网。设备名、配网热点、蓝牙和投播的默认名称使用 `S1-Souds-XXXX`、`SL1-Souds-XXXX` 或 `MINI-S1-Souds-XXXX`，`XXXX` 取无线 MAC 地址末四位。

1. 手机连接音箱热点，打开[配网页](http://192.168.76.1/)，选择 2.4 GHz Wi-Fi。隐藏网络可手动填写 SSID。
2. 提交后保留配网页，让手机回到同一无线网络。浏览器通过 mDNS 获取并显示音箱的 IPv4 地址。也可以用 Micro-USB 数据线连接电脑，通过上表的管理页查看 `#wifi`。
3. 需要再次配网时，在 `#system` 打开或关闭「配网模式」。也可以长按电话键 6 秒后松开，SL1 使用麦克风静音键。配网窗口持续 10 分钟。

手机也可在 Home Assistant App 的「设置 → 设备与服务」选择附近的 Improv via BLE 设备提交 Wi-Fi 信息。三款设备均提供蓝牙配网。S1 和 SL1 默认还可接入 ESPHome 语音卫星与 Music Assistant 的 Sendspin 播放器。MINI-S1 默认固件提供本地唤醒，ESPHome 语音和 Sendspin 仍处于实验阶段。[Home Assistant 接入与联调](docs/home-assistant.md)

正常系统的 Micro-USB 网口默认使用 CDC NCM，电脑自动获取地址。局域网内默认可用音箱的 Wi-Fi IP 修改设置。在 `#security` 可设置登录验证和访问范围，或为 Dropbear SSH 配置公钥。

## 播放与声音

| 功能 | 用法 |
| --- | --- |
| 蓝牙、AirPlay、DLNA | 从手机或电脑选择音箱名称。长按播放／暂停键 3.5 秒后松开可开关蓝牙。DLNA 接收器支持 HTTP 和 HTTPS，包含 MP3、FLAC、APE、AAC、M4A 和 WAV 解码组件。网络播放缓冲目标为 5 秒，顺序传输的 APE 支持播放和暂停。 |
| 音乐 `#music` | 收听电台，或用内网 IPv4 地址连接 NFS 和 SMB。共享地址可填 `nfs://192.168.1.10/export` 或 `smb://192.168.1.10/share`，音乐子目录另填 `Music`。网易云音乐和 QQ 音乐扫码登录属于实验功能，QQ 音乐的授权回调仍有兼容性问题。 |
| 声音 `#sound` | 调节 0–100 主音量、十段均衡器及开机、操作和唤醒提示音。三款音箱均为单扬声器。 |
| 语音 `#voice` | 查看麦克风电平和声源方向。先暂停音乐，再按页面提示分别做房间扫频与麦克风方位校准。 |
| 灯光 `#ring` | 设置待机、启动和音乐灯效。音量反馈按机型使用亮灯数量或亮度。 |

## 从源码构建

本仓库是 Buildroot 外部树。当前使用 Buildroot `2026.02.3` 和 Linux `7.3.8`。在仓库根目录运行命令，先将示例中的 `/path/to/...` 换成本地路径。构建过程将文件写入 `out/<BOARD>/`。[源码版本与 SHA-256](tools/sources.lock)

- 主机需要 Git、GNU Make、Docker、Python 3、Go 1.22 或更高版本、`curl` 和 `shasum`。保留 Git 文件的执行权限与符号链接。
- 内核和 ARM64 根文件系统使用 `linux/arm64` 容器。MINI-S1 根文件系统与 S1 的 Amlogic 打包使用 `linux/amd64` 容器。跨架构构建时，Docker 需要能运行对应平台的镜像。
- 原厂唤醒库、模型及 SL1 板级资源由本地导入。脚本按清单校验 SHA-256。首次下载依赖需要联网，后续构建复用 `.cache/` 和各板的 Docker 卷。

### CMCC-S1

从原厂 `system` 解包得到包含 `usr/lib` 和 `etc/sai_swos` 的根目录。下列命令生成内核和根文件系统。制作带 Recovery 的首刷包与网页升级包还需本地签名密钥、原厂引导组件和 Amlogic 打包器。[S1 完整打包步骤](boards/cmcc-s1/README.md)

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

### MINI-S1

从本型号原厂 `system` 导入 MIPS 唤醒库和模型。只需检查硬件时，可直接运行 `make BOARD=mini-s1 ram-image` 构建 BusyBox 诊断镜像。首刷工具另需原机 U-Boot 备份。[macOS 首刷](boards/mini-s1/installer/README.md) · [Windows 首刷](boards/mini-s1/installer/Windows.md)

```sh
boards/mini-s1/wake/import.sh /path/to/mini-s1-rootfs
make BOARD=mini-s1 JOBS=8 web-upgrade
```

## 网页升级包

| 型号 | 签名包相对路径 | 安装方式 |
| --- | --- | --- |
| S1 | `out/cmcc-s1/recovery-upgrade/CMCC-S1-web-upgrade.tar.gz` | 由 `recovery-upgrade` 生成，独立 Recovery 写入 `system` 和 `boot`。 |
| SL1 | `out/cmcc-sl1/firmware/CMCC-SL1-ab-update.tar.gz` | 需要兼容 A/B 的 U-Boot。写入备用槽，试启动后由系统确认。 |
| MINI-S1 | `out/mini-s1/nand-candidate/CMCC-MINI-S1-web-upgrade.tar.gz` | Recovery 写入 `system` 和 `kernel`。空间不足时按页面提示通过 USB 再上传同一个包。 |

**签名密钥决定已有设备能否接受后续升级。** S1 首次打包前运行 `recovery-key`，SL1 和 MINI-S1 默认在首次构建时生成密钥。请单独备份每个型号的密钥目录，换电脑时先恢复原密钥。已有设备会用安装时写入的公钥验证升级包。私钥、设备备份和构建产物保存在本地。

## 开发与来源

| 入口 | 内容 |
| --- | --- |
| [Makefile](Makefile) · [configs](configs/) | 选择板型，加载对应的 Buildroot 配置与构建目标 |
| [boards/common](boards/common/) · [boards](boards/) | 共用启动服务、补丁，以及各板的内核、设备树、根文件系统和镜像工具 |
| [app/webui](app/webui/README.md) · [app/factory-wake](app/factory-wake/) | Go 管理服务、前端、声学处理与 ARM32 唤醒程序 |
| [package](package/) · [tools](tools/) | Buildroot 软件包、依赖校验、Docker 构建器与离线测试 |
| [整合方案](docs/整合方案.md) | 早期 S1、SL1 合并设计及迁移背景 |

只改管理服务时，可在 `app/webui` 目录执行 `go test ./...`。语音协议测试和家庭语音实验见 [HA 开发说明](docs/home-assistant.md)。

Web 界面基于 [lidar-mainline](https://github.com/LeagueRaINi/lidar-mainline)，语音与音乐接收使用 [voice-music-assistant](https://github.com/nblky/voice-music-assistant) 和 [sendspin-cpp](https://github.com/Sendspin/sendspin-cpp)。AirPlay 与 DLNA 分别基于 [Shairport Sync](https://github.com/mikebrady/shairport-sync) 和 [GMediaRender](https://github.com/hzeller/gmrender-resurrect)。各组件的许可与版权信息见对应源码、软件包定义及 [Web 许可文件](app/webui/COPYING)。

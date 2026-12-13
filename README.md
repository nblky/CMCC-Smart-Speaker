# CMCC-Smart-Speaker

本仓库按 `BOARD` 构建智能音箱固件。CMCC-S1 和 CMCC-SL1 使用同一份 Linux 7.3.8、Buildroot 2026.02.3、Web UI、原厂「和苗和苗」唤醒包、声学算法、ESPHome／Sendspin 和配网流程。公共服务位于 `boards/common` 和 `package`，网页和声学算法位于 `app/webui`。每款设备在 `boards/<型号>` 配置设备树、驱动、ALSA 通道、面板与分区格式。两套固件按型号独立生成。

## 构建 DuerOS MINI-S1 内存诊断镜像

君正 X1830 的 MINI-S1 使用同一份 Linux 7.3.8 源码。运行 `make BOARD=mini-s1 ram-image` 生成 MIPS32 小端内存诊断镜像。[MINI-S1 构建及 USB 验证](boards/mini-s1/README.md)

## 构建 CMCC-SL1

导入 SL1 板级资源和 S1 唤醒资源后，运行 `make BOARD=cmcc-sl1 SL1_VERSION=版本号 web-upgrade`。内核 FIT、Buildroot 系统镜像和签名网页升级包输出到 `out/cmcc-sl1/firmware/`。已安装兼容 A/B 引导的 SL1 可在 `#system` 上传签名包，交替更新 A、B 槽。SL1 的首装和引导由独立工程管理。[CMCC-SL1 构建及验证](boards/cmcc-sl1/README.md)

## 构建 CMCC-S1

在装有 Docker、Python 3、curl 和 shasum 的主机运行。当前构建容器使用 Linux ARM64，适合 Apple Silicon 和 ARM64 Linux。从 CMCC-S1 的原厂 `system` 备份解包后，先导入并校验语音唤醒资源。

```sh
python3 tools/import-factory-wake.py /path/to/unpacked/stock/rootfs
make -j2 firmware BOARD=cmcc-s1
```

Buildroot 2026.02.3、Linux 7.3.8、Arm GNU 14.3 和无线固件的下载地址与 SHA-256 见 `tools/sources.lock`。Buildroot 构建缓存位于 Docker 卷 `cmcc-speaker-s1-arm64`，源码归档和下载缓存位于 `.cache/`。构建产物出现在 `out/cmcc-s1/images/`。

| 文件 | 用途 |
| --- | --- |
| `boot-ram.img` | 从 U-Boot 的 `0x06000000–0x08ffffff` 内存窗口加载的测试镜像 |
| `boot.img` | NAND 的 Linux 启动镜像 |
| `system.ubi` | Buildroot 根文件系统 |
| `linux.dtb` | Linux 设备树，Amlogic 升级包写入 `_aml_dtb` |

USB 管理页地址为 `http://192.168.78.1/`，Mac 通过 ECM 获得 `192.168.78.2`。连接 Wi-Fi 后，同一局域网也可通过路由器为 `wlan0` 分配的 IPv4 地址打开管理页。适配版启动时按分区名查找原厂 `data`，在现有 UBIFS 的 `cmcc-s1-settings` 目录保存 Wi-Fi、Web、投播设置以及 BlueZ 配对记录。数据卷不可用时，系统使用 RAM。实机通过内存镜像重启后自动连回 Wi-Fi，并恢复了网页保存的投播名称。[持久化记录](out/cmcc-s1/adaptations/persistence-reboot.log)

实机已从内存启动 Linux 7.3.8 和 Buildroot 2026.02.3。Chromium 通过 USB 打开管理页并读取设备状态，Web 接口完成 Wi-Fi 扫描。ALSA 完成 48 kHz 播放和 16 kHz 采集，BlueZ、触摸输入设备和 36 路灯环 PWM 均已注册。Wi-Fi 入网及蓝牙音频配对待验收。[启动记录](out/cmcc-s1/ram-boot.log) · [浏览器记录](out/cmcc-s1/board-browser.log) · [音频记录](out/cmcc-s1/board-audio.log)

S1 的 NTP8810 驱动在首次准备播放时写入从原厂提取的 50 条 48 kHz EQ 系数。S1 与 SL1 的声音页均提供原厂、自定义，以及十种曲风预设。十段用户 EQ 在播放 PCM 上处理，中心频率从 31 Hz 到 16 kHz，每段以 0.5 dB 调节，范围为 ±15 dB。SL1 使用自己的 44.1 kHz 原厂滤波器。选择原厂或关闭用户 EQ 时，用户层按原样传递 PCM。十条曲线取自本机 QQ 音乐 Mac 11.11.1「银河音效 → 均衡器」的十个滑块位置，在固件中每个可见刻度按 1 dB 换算。以应用保存的流行预设 freqNums 校核，从 31 Hz 到 16 kHz 分别为 +4、+2、0、−3、−6、−6、−3、0、+1、+3。播放使用本项目的 PCM 滤波器与增益余量。旧版六段设置保留在原文件中，新版从原厂模式开始。诊断页显示 SCPI 提供的 CPU 频率、调频策略和温度，设备时钟由 NTP 校准。[原厂系数校验](out/cmcc-s1/speaker-eq/factory-coefficients.log) · [诊断采样](out/cmcc-s1/speaker-eq/telemetry-final.json)

DLNA 使用 Buildroot 编译的 GMediaRender 和 GStreamer，默认启用，优先在已入网的 Wi-Fi 上广播，USB ECM 可用于离线投播测试。

AirPlay 默认启用，Web 页面可开关接收器并修改名称，默认名称为 `CMCC-S1 AirPlay`。Shairport Sync 和 NQPTP 提供 AirPlay 2 接收服务，音频以 48 kHz、16 位双声道送入 `cmcc_speaker`。音箱入网时优先使用 Wi-Fi，否则使用 USB ECM。AirPlay 与 DLNA 共用播放锁。双客户端的 DLNA 用例沿用 SL1 的来源 IP 判定和队列保护。[双向接管](out/cmcc-s1/speaker-eq/airplay-dlna-final.log) · [双客户端回归](out/cmcc-s1/speaker-eq/dlna-final.log)

适配版通过 BlueALSA 注册蓝牙 A2DP 接收器。48 kHz 的 ALSA `dmix` 负责共用扬声器输出。Web 颜色选择器可控制 12 颗灯的整圈颜色，RGB 排列已经实机校正。播放／暂停触摸键实测可暂停 DLNA。Web 能显示 PDM 麦克风就绪和采集状态，采集链路通过 16 kHz 实测。[面板实测](out/cmcc-s1/adaptations/panel-retest.log) · [硬件验收](out/cmcc-s1/adaptations/final-hardware.log)

统一音量版让 Web、DLNA、AirPlay 和音量＋／－使用同一个 0–100 主音量。音量键沿用 SL1 的 12 档增益步进。扬声器通过 ALSA 应用主增益，手机蓝牙源的音量另外由 BlueALSA 处理。实机验证了 Web 与 DLNA 双向读回，以及经典 AirPlay 的双向音量控制。四个外圈触摸键分别控制音量＋、音量－、PDM 麦克风采集静音和播放／暂停。音量及静音状态存放在 `data` 的设置目录。[Web／DLNA 实测](out/cmcc-s1/volume/web-dlna.log) · [AirPlay 实测](out/cmcc-s1/volume/airplay-bridge-final.log) · [按键事件](out/cmcc-s1/volume/key-trace.log)

提示音安装在音箱的 `/usr/share/cmcc-s1/sounds/`，包含开机、调音量、麦克风静音与解除、配网和蓝牙状态。蓝牙开启、连接和断开音来自 SL1 本地备份，进入配对时使用两声短音。原始文件名和摘要记录在资源目录中。[提示音来源](boards/cmcc-s1/rootfs-overlay/usr/share/cmcc-s1/sounds/sources.json) · [蓝牙播放记录](out/cmcc-s1/volume/bt-prompt-events.log)

## Home Assistant 与 Music Assistant

CMCC-S1 随固件启动 `linux-voice-assistant-cpp`，以 `CMCC-S1` 在局域网发布 ESPHome 语音卫星（TCP 6053）。Home Assistant 的 ESPHome 集成可自动发现，也可按音箱的 Wi-Fi IP 手动添加。出厂启用原厂「和苗和苗」。升级前若只选过随上游附带的英语模型，服务回退到本机的「和苗和苗」。之后训练的中文唤醒词可通过 ESPHome 的模型配置接入。识别后的语音处理和应答由 HA Assist 流水线负责。原厂引擎使用独立的 ARM32 进程，在音箱上处理语音助手提供的 16 kHz PCM。

CMCC-S1 的 `#voice` 页面显示设备语音服务的等待唤醒、收音、处理、回复和静音状态。收音时 12 颗灯一起亮青色，会话结束后恢复待机颜色。实机 RAM 启动期间，真人唤醒、ESPHome 测试客户端接收 PCM 和实体灯环均已验证。完整 Assist 对话需连接 Home Assistant 实例验证。[实机记录](out/cmcc-s1/voice-ui/assist-and-led.log) · [升级包](out/cmcc-s1/voice-ui/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/voice-ui/SHA256SUMS)

同一进程内置 Sendspin，并通过 `_sendspin._tcp` 发布 TCP 8928。Music Assistant 的 Sendspin 提供方可发现音箱。上游要求 Music Assistant 2.10.7+ 或 2.11.0b4+。播放通过 CMCC-S1 的 ALSA 扬声器链路，音量接入 12 档主音量，HA 麦克风静音与面板状态联动。

从 NAND 启动并挂载原厂 `data` 后，HA 首选项和 Sendspin 身份保存在 `cmcc-s1-settings/ha/`。RAM 验证时这些文件保存在运行时目录。S1 原厂从 PDM 采集四麦，通过 Amlogic loopback 回采 TDM‑C 的左右播放通道。原厂 SoundAI 前端用 `SaiAecProcess` 做回声消除，并在阵列处理链路里做声源定位。新版 Linux 通过 ALSA 采集同一播放回采，回声消除使用 WebRTC AEC3，定位与房间测量使用仓库内的 `internal/acoustics`。

新版已通过 S1 内存启动和 Amlogic 分区载荷校验。ESPHome 客户端实测枚举媒体播放器和唤醒词，调节音量时 Web 显示相同档位。Sendspin 已通过加密握手和测试音频推流。HA Assist 语音对话与 Music Assistant 实例的联调留待接入时验证。[升级包](out/cmcc-s1/ha/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/ha/SHA256SUMS) · [ESPHome 实测](out/cmcc-s1/ha/esphome-api.log) · [Sendspin 实测](out/cmcc-s1/ha/sendspin-stream.log)

`#voice` 沿用 lidar-mainline 的卡片和监听图，顶盖使用 S1 的四麦克风孔和中央电话键布局。指示灯的 12 段在底部麦克风孔下方留缝。测量房间声学会播放扫频，并显示实际回采到的延迟和直达声／混响比。声源方位需要用同一页面录入四个麦克风孔对应的通道。测量结果和方位映射保存在本机 `acoustics.json`。[实机测量](out/cmcc-s1/voice-dsp/room-measurement.log) · [新版升级包](out/cmcc-s1/voice-dsp/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/voice-dsp/SHA256SUMS)

## 组装 USB Burning Tool 镜像

```sh
make upgrade BOARD=cmcc-s1 STOCK_DIR=/path/to/stock-boot-components AML_PACKER=/path/to/aml_image_v2_packer_new
```

原厂启动组件目录提供 `u-boot.bin.usb.bl2`、`u-boot.bin.usb.tpl`、`boot-multidtb.img`。Amlogic 打包器是 Linux x86_64 可执行文件。升级包与校验值输出到 `out/cmcc-s1/`。USB 启动组件供烧录时加载，镜像的分区写入清单包含 `boot`、`system`、`_aml_dtb`。

本版升级包已通过 Amlogic 校验，三个分区载荷解包后与构建产物逐字节一致。实机测试使用内存镜像，升级包的 NAND 烧录与冷启动待验收。[升级包](out/cmcc-s1/CMCC-S1-buildroot-update.img) · [分区验证](out/cmcc-s1/packer-verify.log) · [SHA-256](out/cmcc-s1/SHA256SUMS)

DLNA 版保存在 `out/cmcc-s1/dlna/`。通过 USB ECM 实测 SSDP 发现、WAV／FLAC／MP3 播放、进度、暂停、停止、音量和静音。Wi-Fi 投播和 NAND 冷启动待实测。[DLNA 升级包](out/cmcc-s1/dlna/CMCC-S1-buildroot-update.img) · [投播测试](out/cmcc-s1/dlna/dlna-smoke.log) · [SHA-256](out/cmcc-s1/dlna/SHA256SUMS)

包含 AirPlay 和 DLNA 的升级包保存在 `out/cmcc-s1/airplay/`，已通过 Amlogic 镜像校验和分区载荷逐字节比对。实机从内存启动后，Mac 经 USB ECM 发现 AirPlay，经典 AirPlay 音频成功送达 ALSA，Web 正确显示「播放中」，Web 开关实测可用。Apple 原生 AirPlay 2 播放、Wi-Fi 投播及 NAND 冷启动待验收。[升级包](out/cmcc-s1/airplay/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/airplay/SHA256SUMS) · [投播测试](out/cmcc-s1/airplay/airplay-classic-playback.log) · [分区验证](out/cmcc-s1/airplay/packer-verify.log)

适配版保存在 `out/cmcc-s1/adaptations/`。实机通过 Wi-Fi 完成了经典 AirPlay 播放和 DLNA 的 WAV、FLAC、MP3 回归。测试手机完成了蓝牙重新配对和 SBC 播放，用户确认手机调节音量有明显变化。BlueALSA 当时记录的绝对音量保持在 127。升级包通过 Amlogic 校验，分区写入项为 `boot`、`system` 和 `_aml_dtb`。保留原厂 `data` 时使用按分区写入，关闭烧录工具的全盘擦除选项。本版 NAND 冷启动和 Apple 原生 AirPlay 2 播放待验收。[适配版升级包](out/cmcc-s1/adaptations/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/adaptations/SHA256SUMS) · [AirPlay](out/cmcc-s1/adaptations/airplay-wifi.log) · [DLNA](out/cmcc-s1/adaptations/dlna-wifi.log) · [蓝牙](out/cmcc-s1/adaptations/bt-volume-confirmed.log)

统一音量版已通过 RAM 实机启动、Amlogic 校验和分区载荷逐字节比对。Apple 原生 AirPlay 2 的音量联动和该包的 NAND 冷启动待验收。[统一音量版升级包](out/cmcc-s1/volume/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/volume/SHA256SUMS)

音频修订版让 Web、DLNA、AirPlay、蓝牙和实体键共用 12 档主音量。调节时从硬件顺序的第 11 颗开始以橘灯显示档位，两秒后恢复待机颜色，开机默认为低亮度蓝色。音量短音使用同一 ALSA 增益。触摸输入先匹配 ADC 有效电压区间，再于松手后确认键码。状态语音优先于等待的音量短音，休眠和解除语音增加了播放前后的静音余量。本包已通过 RAM 启动和 Amlogic 分区校验。[音频修订版升级包](out/cmcc-s1/audio-refine/CMCC-S1-buildroot-update.img) · [SHA-256](out/cmcc-s1/audio-refine/SHA256SUMS)

## CMCC-S1 安全设置

从 USB 管理页打开 `#security` 可以设置网页登录范围、限制网页仅从 USB 访问，以及设置 Dropbear SSH 的访问范围。网页默认可从 USB 和 Wi-Fi 访问，SSH 默认关闭。在页面填入 OpenSSH 公钥后，可以从所选网络使用 `ssh root@设备IP` 连接。SSH 登录公钥、设备 SSH 主机密钥和访问范围保存在 `data`。

## CMCC-S1 手机配网

长按电话键 6 秒并松开。音箱会开启配网热点并广播 Improv via BLE，两者共用 10 分钟配网窗口。再次长按电话键可重新计时。在 Home Assistant 手机 App 中允许蓝牙权限，打开「设置 → 设备与服务」，在发现列表中选择对应的 Improv via BLE 设备并提交 2.4 GHz Wi-Fi 名称和密码。配网成功后，在同一页面添加 ESPHome 语音设备。 [Home Assistant 配网说明](https://www.home-assistant.io/integrations/improv_ble/)

也可连接 `S1-Souds-XXXX` 热点后打开 `http://192.168.76.1/`。两种入口使用同一套 Wi-Fi 配置和连接结果。

## CMCC-S1 网页升级

首次通过 USB Burning Tool 安装 `CMCC-S1-recovery-install.img`。烧录清单写入 `boot`、`system`、`recovery` 和 `_aml_dtb`。选用按分区写入，关闭全盘擦除，以保留 `data` 及其设置。此镜像会替换原厂 recovery。

从这套 NAND 固件启动后，在 `#system` 上传 `CMCC-S1-web-upgrade.tar.gz`，校验通过后点「确认安装并重启」。设备把签名包保存在 `data`，通过 `misc` 的 `boot-recovery` 请求引导原厂 U-Boot 启动独立 recovery。recovery 校验 Ed25519 签名和镜像 SHA-256，先流式写入 `system` 的 UBI `rootfs` 卷，再写 `boot`。两份镜像通过回读校验后，才清除升级请求。网页包更新 Linux 内核和根文件系统。更新 recovery 或 U-Boot 使用的 `_aml_dtb` 时使用 USB 安装包。

测试机完成 USB 分区写入和 NAND 启动，并通过网页安装包完成 `system` 和 `boot` 回读。另一次测试在 `rootfs` 卷写入 4 MiB 后中断，确认 UBI 更新标志仍为 `1`，随后通过 Linux SysRq 无同步复位。原厂 U-Boot 自动进入 recovery，同一签名包重刷成功。实物拔下 12 V 电源的验证待补。 [首次烧录](out/cmcc-s1/recovery-upgrade/nand-first-boot.log) · [网页安装](out/cmcc-s1/recovery-upgrade/web-install.log) · [中断重试](out/cmcc-s1/recovery-upgrade/web-power-test.log)

USB ECM 使用每台设备固定的 MAC 地址。测试机通过网页安装修订版并再次重启，Mac 两次都自动拿到 `192.168.78.2`，设备管理页恢复访问。[修订版升级](out/cmcc-s1/recovery-upgrade/web-ecm-install.log) · [重启验证](out/cmcc-s1/recovery-upgrade/usb-ecm-reboot.log)

在同一套密钥下构建 NAND 系统、recovery 和后续网页包。仅公钥参与 Buildroot 镜像构建。以下首次生成密钥的命令会创建一个新的本地目录。

```sh
make recovery-key CMCC_S1_KEY_DIR=.cache/cmcc-s1-upgrade-key
make rootfs CMCC_S1_KEY_DIR=.cache/cmcc-s1-upgrade-key
make kernel
make recovery-upgrade CMCC_S1_KEY_DIR=.cache/cmcc-s1-upgrade-key \
  FIRMWARE_VERSION=2026-12-09-recovery KERNEL_RELEASE=7.3.8 \
  STOCK_DIR=/path/to/stock-boot-components AML_PACKER=/path/to/aml_image_v2_packer_new
```

产物放在 `out/cmcc-s1/recovery-upgrade/`。打包主机需要 Go、Python 3、`fdtput` 和 Docker。`recovery-ram-test.img` 从内存启动后以只读方式挂载 `data`，用于验证已暂存的签名包。旧版 `make-web-upgrade.py` 仍可生成仅供校验的 TAR。

## 导入基线

- S1 的启动格式、设备树、NAND／音频补丁和 ALSA 配置来自原 `voice-music-assistant` 工作树的 Linux 7.3.8 灯环版。
- 共享 Web 来自 SL1 的 `firmware/webui` 工作树，包含已实测的投播状态和界面改动。源文件保留其版权和许可说明。

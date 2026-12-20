# 需求与迁移范围

[工程手册](README.md) · [验收用例](verification.md)

## 用户和边界

日常使用者通过按键、语音、HA 和手机遥控音箱。家庭管理员负责配网、成员、权限和更新。前端作者只依赖带版本的接口及设备能力。固件维护者需要在失去 Wi-Fi、HA 或新版服务时仍能诊断、恢复。

首发板为 [CMCC-S1](../../boards/cmcc-s1/README.md)，A113X ARM64，256 MiB RAM，256 MiB NAND，四麦，单扬声器，12 颗 RGB 灯。优先保障唤醒与播放。SL1 和 MINI 继续使用原有构建与运行路径，不把 S1 的混音器、按键或分区布局用于其他机型。

## 需求追踪表

阶段对应[实施计划](verification.md)。P0 关系到控制正确性、隐私和恢复。P1 覆盖可替换界面与原有能力迁移。P2 属于独立扩展。所有验收项均指目标行为，当前完成情况以测试记录为准。

| 编号 | 优先级 | 可验证的结果 | 阶段 | 验收 |
| --- | --- | --- | --- | --- |
| S1-01 | P0 | 硬件控制无需浏览器或 HA 在线，主音量只有一个写入者 | M1–M2 | T01、T02、T06 |
| S1-02 | P0 | 绝对音量、12 档、媒体静音恢复、麦克风静音互不混淆，外部回报不会触发加档 | M1–M2 | T02、T03 |
| S1-03 | P0 | 能追溯每次调档、来源、按键时长和相邻语音阶段，默认不写 NAND | M1–M2 | T03、T08 |
| S1-04 | P0 | 保留本地唤醒、AEC、打断和麦克风隐私控制，语音结束不覆盖用户音量 | M2–M3 | T04、T06 |
| S1-05 | P0 | HA 保留同一设备和卫星标识，ESPHome 和 Sendspin 独立开关，离线状态可见 | M3 | T05、T06 |
| S1-06 | P0 | 常驻、峰值、CPU、写盘与可用存储可复测，迁移后给语音留出余量 | 各阶段 | T07 |
| S1-07 | P0 | 未认证 LAN 客户端不能管理设备，USB 恢复可用，日志与凭据分离 | M3–M4 | T08、T09 |
| S1-08 | P1 | 同一套 v1 API 支持不同静态前端。移动端首页可调音量并区分播放与收音状态 | M0、M3 | T01、T10 |
| S1-09 | P1 | 蓝牙、AirPlay、DLNA、NAS、电台、音效、灯环、闹钟与配网逐项验收 | M3–M4 | T06、T10、T11 |
| S1-10 | P0 | 系统升级和服务升级分开。错误包拒绝安装，服务试运行失败可回退，保留用户设置 | M4 | T09、T12 |
| S1-11 | P1 | Qwen3-ASR 只做 STT。HA 选择对话代理及 TTS，模型无需下发音箱 | M3 | T04、T05 |
| S1-12 | P2 | 任一台发起录入，全屋从中心识别人，音箱不保留模板。未知成员也能唤醒 | M5 | T13 |
| S1-13 | P2 | 按需编译本地 MCP。只有显式允许的工具能改变设备状态 | M0、M2 | T01、T08 |

## 现有能力迁移清单

表中路径省略 Go 的 `/api/`。按业务能力分批替换。旧版 `volume` 是从 0 开始的档位索引，新版 `percent` 是绝对百分比。兼容层应显式转换。

| 功能域 | Go 入口与依赖 | 迁移归属及保留行为 |
| --- | --- | --- |
| 页面与会话 | [server.go](../../app/webui/server.go) 中的 `session`、`login`、`logout`、`set-auth`、`password`、`usb-auto`、`state` | 受控 Web 入口，认证、来源检查、USB 恢复、兼容旧书签。拆分大快照 |
| 设备音频 | [speaker_audio.go](../../app/webui/speaker_audio.go) 的 `volume`、`volume-percent`、`media-mute`、`mic` 和 [speaker_keys.go](../../app/webui/speaker_keys.go) | Rust 板端状态和混音器。保留 `tr-volume` 命令行与本地数据报协议 |
| 接收器 | `receiver-settings`、`set-receiver`、`remote-playback`、`dlna-service`、`bt-*` | Rust 选择当前源。BlueALSA、AirPlay、DLNA 和 Sendspin 保留各自音频进程或模块，验证双向同步 |
| 音源与文件 | [music.go](../../app/webui/music.go) 的 `music/{settings,mount,unmount,list,play,control}`，`upload`、`play`、`pause`、`stop`、`seek`、`remove` | 曲目 ID、队列及焦点归播放控制。库扫描按需执行。凭据只写，文件操作限定媒体目录 |
| 音效与提示 | `user-eq`、`speaker-eq`、`sound-settings`、[PCM 插件](../../app/webui/pcm/pcm-cmccusereq.c) | Rust 管配置与联动，现有插件处理实时音频。保留上限衰减、开机音量、提示音开关和校准 |
| 灯与闹钟 | `rgb`、`set-ring`、`ring-settings`、`ring-frame`、[alarms](../../app/webui/alarms.go) | Rust 统一灯效优先级和本地时钟。单次与周期闹钟保留，倒计时随重启清空。区分 HA 计时器 |
| 语音和家庭 | `voice`、`voice-calibrate`、`voice-orient`、`integrations`、`set-integration`、[household](../../app/webui/voice_household.go) | 继续使用 C++ 采集、唤醒和 HA 协议。Rust 管板端交互与校准任务。现有模板方案单独迁移 |
| 网络与安全 | `wifi-*`、`station`、`link`、`security`、[配网](../../app/webui/provision.go) 与 Improv BLE | 管理入口按权限分区。保留失败恢复、AP 和物理按键配网。SSH 继续默认关闭 |
| 诊断与运维 | `telemetry`、`diag`、`diagnostics`、`diagnostics-save`、`file`、`directory`、`preview`、`reboot` | 使用有界事件和允许读取的诊断项。逐项审核旧文件接口，诊断导出限授权用户 |
| 升级 | `firmware-{status,check,stage,install,recovery}`、[现有升级工具](../../app/webui/cmd/) | Recovery 保留系统职责。新服务更新使用独立包与受限安装器。主机工具可继续使用 Go |

旧版 Go 的 `cmcc-web` 还承担 `tr-volume`、诊断命令和开机辅助任务。移除常驻进程前，逐项核对 [Buildroot 包](../../package/cmcc-web/cmcc-web.mk)、[公共启动脚本](../../boards/common/rootfs-overlay/etc/init.d/) 和 `tools/build-rootfs.sh` 中的引用。仅替换网页会留下这些运行依赖。

## 以后再评估

Speaker OS 已集成 sherpa-onnx 单词检测。多唤醒词、目标说话人提取及新 AI 代理单独评估。在同一台音箱上对照原厂与新版的误触发率、播放中召回率和资源开销。支持两个词的产品目标不预设必须同时运行两套推理引擎。其他机型先复用业务契约，板级适配等 S1 的接口稳定后再开展。

# 音箱管理服务 cmcc-web

CMCC-S1、CMCC-SL1 和 CMCC-MINI S1I 共用 `cmcc-speaker/webui`。启动服务从各板的 `/etc/default/cmcc-web` 导出型号、USB 地址、采样率和音频设备。公共运行目录 `/run/cmcc-web`，持久设置绑定点 `/run/cmcc-config`。只有 `cmcc_s1_eq.go` 等直接访问单板硬件的实现、存量接口及协议保留板型标识。[板型与连接方式](../../README.md) · [Buildroot 包定义](../../package/cmcc-web/cmcc-web.mk)

界面源自 [lidar-mainline 的固定提交](https://github.com/LeagueRaINi/lidar-mainline/tree/b4632ac02a9efc5a4104a2ab6a8ace1bf483d90e/tools/webui)，沿用 GPL-2.0-only。现在直接维护项目模板与静态资源，不加载上游 CGI 和整页替换脚本。

## 修改界面与后端

| 入口 | 用途 |
| --- | --- |
| [assets/index.html](assets/index.html) · [assets/theme.js](assets/theme.js) · [assets/style.css](assets/style.css) | 页面模板、主题与样式；只从服务端填入机型及管理 IP |
| [assets/app.js](assets/app.js) · [assets/speaker.js](assets/speaker.js) | 导航、各板硬件显示、音箱控制和状态刷新 |
| [server.go](server.go) · [provision.go](provision.go) | HTTP 路由、登录、设备状态、热点和蓝牙配网 |
| [assets/music.js](assets/music.js) · [music.go](music.go) · [music_share.go](music_share.go) | 电台与 NFS、SMB 共享曲库 |
| [diagnostics.go](diagnostics.go) · [telemetry.go](telemetry.go) | 诊断快照、导出、运行状态采样和日志限制 |
| [speaker_keys.go](speaker_keys.go) · [user_eq.go](user_eq.go) · [pcm](pcm/) | 按键手势、十段 EQ 预设和 ALSA 插件 |
| [internal/acoustics](internal/acoustics/) · [voice_household.go](voice_household.go) | 声源方向、房间测量和家庭语音实验 |
| [cmd/cmcc-upgrade](cmd/cmcc-upgrade/) · [internal/fwupgrade](internal/fwupgrade/) | 普通包的机型、镜像、容量与完整性检查及安装工具，不依赖发布密钥 |
| [cmd/cmcc-transition](cmd/cmcc-transition/) | 主机专用旧格式过渡封装，见[过渡指南](../../docs/transition.md) |

页面和静态资源通过 `go:embed` 编入程序。修改 JavaScript、CSS 或 HTML 后需要重新构建 `cmcc-web`。构建固件时，仓库的 [Buildroot 脚本](../../tools/build-rootfs.sh) 会在已有构建卷中重新编译这个软件包。

## 本地验证

在本目录执行以下命令。`go test` 覆盖管理服务及升级工具。`-race` 需要支持 Go 竞态检测的主机和 C 编译器。

```sh
go test ./...
go test -race ./...
```

前端可用 `for f in assets/*.js; do node --check "$f" || exit 1; done` 做语法检查。真实的蓝牙配对、麦克风、面板及灯光交互依赖设备端服务。ESPHome 和 Sendspin 联调见 [Home Assistant 开发说明](../../docs/home-assistant.md)。

## 音量与均衡器

Web 主音量使用 0–100，实体键步进和灯光反馈由机型决定。S1 的 NTP8810 保留 48 kHz 原厂系数，SL1 使用 44.1 kHz 原厂滤波器。共用十段 EQ 在 PCM 层处理，频点为 31、62、125、250、500、1000、2000、4000、8000、16000 Hz，增益范围 ±15 dB，步进 0.5 dB。

十种曲风预设参考 QQ 音乐 Mac 11.11.1「银河音效」均衡器的滑块位置，按每个可见刻度 1 dB 换算。滤波与增益余量由本项目的 PCM 插件实现。选「原厂」时十段微调归零。[滤波实现](pcm/pcm-cmccusereq.c) · [许可文件](COPYING)

## 2026.12.2-dev 共用控制

概览的「闹钟与计时器」打开本地编辑器。`alarms.json` 通过共用设置目录原子保存。默认时区为 UTC+08:00，可选择固定偏移，不自动切换夏令时。可设置 12 个闹钟，支持单次、每天、周一至周五和周末。系统时间尚在 1970 年时等待校时。断电期间错过的闹钟不补响。计时器独立于网络校时，重启后清除。铃声使用提示音通道和独立音量，播放键或网页均能停止，两分钟自动停止。此功能无需开启 ESPHome，和 HA 服务器上的闹钟列表相互独立。

三板统一从 `user-eq` 控制音量和十段均衡器。S1 与 MINI S1I 使用 48 kHz，SL1 使用 44.1 kHz。最大音量设为 0 至 −30 dB 衰减，关闭均衡器后仍生效。开机音量可设为 1 至 100%，选系统默认时使用原有启动策略。低、中、高音在当前曲线上叠加 ±6 dB，最终每段限制为 ±15 dB。响度增强使用软件软限幅。保持音频输出选项会在空闲时向混音器写入静音，可能增加耗电。两项均默认关闭。三款当前都不提供 AUX 输入，只有提供对应设备配置行时才会展示 AUX 卡片。

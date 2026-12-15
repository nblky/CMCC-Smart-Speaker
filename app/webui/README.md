# 音箱管理服务 cmcc-web

CMCC-S1、CMCC-SL1 和 MINI-S1 通过 Buildroot 的 `cmcc-web` 包构建同一份 Go 服务。Go 模块名 `cmcc-sl1/webui` 与部分 `sl1` 路径沿用早期实现。设备启动时读取各板的 `/etc/default/cmcc-web`，获得型号、USB 地址、播放采样率和音频设备等参数。[板型与连接方式](../../README.md) · [Buildroot 包定义](../../package/cmcc-web/cmcc-web.mk)

## 修改界面与后端

| 入口 | 用途 |
| --- | --- |
| [lidar/index.html](lidar/index.html) · [lidar/api.cgi](lidar/api.cgi) | 上游页面及原始协议参考，基于 [lidar-mainline 的固定提交](https://github.com/LeagueRaINi/lidar-mainline/tree/b4632ac02a9efc5a4104a2ab6a8ace1bf483d90e/tools/webui) |
| [lidar.go](lidar.go) · [assets/lidar-sl1.js](assets/lidar-sl1.js) | 页面注入、硬件差异、导航、控件和状态刷新 |
| [server.go](server.go) · [provision.go](provision.go) | HTTP 路由、登录、设备状态、热点和蓝牙配网 |
| [assets/music.js](assets/music.js) · [music.go](music.go) | 电台、共享曲库和在线音乐服务 |
| [speaker_keys.go](speaker_keys.go) · [user_eq.go](user_eq.go) · [pcm](pcm/) | 按键手势、十段 EQ 预设和 ALSA 插件 |
| [internal/acoustics](internal/acoustics/) · [voice_household.go](voice_household.go) | 声源方向、房间测量和家庭语音实验 |
| [cmd/cmcc-s1-upgrade](cmd/cmcc-s1-upgrade/) · [internal/s1upgrade](internal/s1upgrade/) | 三款设备的签名、验包与安装工具 |

页面和静态资源通过 `go:embed` 编入程序。修改 JavaScript、CSS 或 HTML 后需要重新构建 `cmcc-web`。构建固件时，仓库的 [Buildroot 脚本](../../tools/build-rootfs.sh) 会在已有构建卷中重新编译这个软件包。

## 本地验证

在本目录执行以下命令。`go test` 覆盖管理服务及升级工具。`-race` 需要支持 Go 竞态检测的主机和 C 编译器。

```sh
go test ./...
go test -race ./...
```

前端可用 `node --check assets/lidar-sl1.js` 和 `node --check assets/music.js` 做语法检查。真实的蓝牙配对、麦克风、面板及灯光交互依赖设备端服务。ESPHome 和 Sendspin 联调见 [Home Assistant 开发说明](../../docs/home-assistant.md)。

## 音量与均衡器

Web 主音量使用 0–100，实体键步进和灯光反馈由机型决定。S1 的 NTP8810 保留 48 kHz 原厂系数，SL1 使用 44.1 kHz 原厂滤波器。共用十段 EQ 在 PCM 层处理，频点为 31、62、125、250、500、1000、2000、4000、8000、16000 Hz，增益范围 ±15 dB，步进 0.5 dB。

十种曲风预设参考 QQ 音乐 Mac 11.11.1「银河音效」均衡器的滑块位置，按每个可见刻度 1 dB 换算。滤波与增益余量由本项目的 PCM 插件实现。选「原厂」时十段微调归零。[滤波实现](pcm/pcm-cmccusereq.c) · [许可文件](COPYING)

# CMCC-S1 第十七版网页与实机验证

2026-12-20，设备从 `2026.12.2-dev-s1rust.16` 通过 USB 管理接口安装 `2026.12.2-dev-s1rust.17`。测试凭据仅在设备上配置，未随包分发。

## 使用

- 通过 Wi-Fi 地址或 USB 管理地址打开根路径。旧书签 `/sl1#voice` 自动进入 `/remote/#voice`。
- 「设置 → 网页登录」提供可选的 6–12 位数字 PIN，仅用于 Wi-Fi。USB 直连免 PIN。默认免密允许局域网访问者更改设置和升级。仅在可信网络使用。
- 「语音」分别显示本地唤醒引擎、模型、配置词、检测计数、内存与阵列。当前仍使用一个「和苗和苗」，暂不支持在线换词。
- 「音乐」管理电台、NFS/SMB 和播放。「设置」提供声音、灯环、闹钟、网络、蓝牙、ESPHome、Sendspin、投放、系统升级、面板备份与诊断。备份范围为媒体音量和待机颜色。
- Go 网关仍负责 HTTP、会话与部分板控。S1 的 `s1services` 构建只内嵌隔离配网页所需资源，其他板型保留原管理页。Vue 在开发机编译，音箱直接提供压缩资源。

## 验证结果

| 项目 | 结果 |
| --- | --- |
| 系统网页包 | 55,355,214 B，SHA-256 `30ae4cba6edae77c68abf2f7df68bbf3f45256bbe1f1d5cdea64c683573d63e9` |
| 镜像 | 沿用第十六版内核、Rust、唤醒组件。boot.img 一致。rootfs.ubifs 为 60,567,552 B，比上版减少 496 KiB |
| 网页 | 四个安装资源合计 56,229 B，实机回读与发布文件一致 |
| 模拟 NAND | 启动通过。使用本版及第十六版 Recovery 分别模拟安装，均通过分区回读、设置保留和失败路径检查 |
| 实机 | 升级后约 88 秒恢复 USB 管理。NAND 启动，Recovery 就绪，Wi-Fi 自动重连，媒体音量保持 63%，麦克风开启 |
| 语音快照 | sherpa-onnx 2.0.4、Zipformer zh-en 3M、四麦就绪。一次采样可用内存 161,996 KiB，唤醒进程匿名驻留 10,776 KiB |
| 登录 | USB 设置 PIN，Wi-Fi 匿名请求返回 401，浏览器使用 PIN 登录成功，退出后再次返回 401，USB 不用登录 |
| 界面 | 360 和 1100 px 检查所有页面布局。模拟请求验证音量、麦克风、PIN 和升级二次确认。实机只读浏览各面板，登录与退出另外实测 |

本次验证范围未覆盖真人远场唤醒、音乐播放中打断、蓝牙配对、实际声学校准或长期稳定性。单次内存读数不代表长期占用。

## 开发机复测

```sh
make BOARD=cmcc-s1 speaker-os-ui
node tools/preview-speaker-ui.mjs
# 主机需可加载 playwright-core，可用 CHROME 指定本机 Chromium 路径
node tools/test-speaker-ui.cjs
(cd app/webui && go test ./... && go test -race -tags s1services ./...)
(cd boards/cmcc-s1/speaker-os/test && python3 -m unittest discover)
```

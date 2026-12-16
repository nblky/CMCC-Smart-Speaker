# Home Assistant 与 Music Assistant

## 连接音箱

1. 在手机上用 Improv via BLE 或热点完成[无线配网](../README.md)。手机与音箱连入同一局域网后，打开音箱管理页的 `#home`。
2. CMCC-S1 和 CMCC-SL1 通过 `linux-voice-assistant-cpp` 运行语音与音乐服务。从 2026.12.2-dev 起，ESPHome 和 Sendspin 初始均关闭，未开启时不监听各自的 TCP 端口。新版升级保留已有开关状态。启用 ESPHome 后，在 Home Assistant 的「设置 → 设备与服务」中添加发现的语音卫星，或手动填写 Wi-Fi IP 和端口 `6053`。选择 Assist 流水线后，用「和苗和苗」测试。
3. 启用 Sendspin 后，Music Assistant 的 Sendspin 提供方可通过 `_sendspin._tcp` 发现播放器，端口为 `8928`。HA 首选项和播放器身份保存在本机持久设置目录的 `ha/` 下。

CMCC-MINI S1I 的默认配置提供 Improv via BLE 配网和本地「小度小度」唤醒。MIPS32 下的 ESPHome 与 Sendspin 只做过单独的内存版握手实验。[CMCC-MINI S1I 验证记录](../boards/mini-s1/README.md)

## 协议与诊断

固件在 Linux 上实现 ESPHome Native API。补丁 `0020` 至 `0026` 对照 ESPHome `2026.12.0b3`（`ab3a972e41`，API 1.20），保留旧客户端的认证应答与语音能力字段。新版能力查询返回语音功能和启动过的 Sendspin 客户端的公开 ID。播放器合并由 Music Assistant 处理。[公共补丁](../package/linux-voice-assistant-cpp/)

- 设备信息：API 和 mDNS 共用 `CMCC.<CMCC_MODEL>`。`CMCC_RELEASE_FILE` 指向 Web 管理页使用的已安装版本记录；缺失时依次回退到 `device.json` 的 `device.firmwareVersion` 和 `unknown`。括号内的 ESPHome 版本表示协议兼容目标。
- 管理入口：`webserver_port` 取 `CMCC_WEB_ADDR` 的端口（默认 80），HA 使用集成的连接主机生成链接。
- 诊断：`Wi-Fi IP Address`（`wifi_ip_address`）和 `Wi-Fi SSID`（`wifi_ssid`）共用 `wlan0` 的一次 `wpa_supplicant STATUS` 查询。服务启动和 API 客户端重连时刷新，平时每 60 秒检查一次，初次订阅后仅推送变化的值。不读取已保存的网络或 USB、配网热点的地址。未连接时两项均为未知；已连上 Wi-Fi 但尚未获得 IPv4 时只显示 SSID。
- 信号强度：S1 和 SL1 的 `cmcc-web` 启动时立即读取一次 `Wi-Fi Signal`（`wifi_signal`）。根据最近一次采样决定下次本地 `SIGNAL_POLL` 查询时间：RSSI ≥ -65 dBm 时为 60 秒，低于 -65 dBm 时为 5 秒。板级状态在两次查询之间复用缓存。查询失败或读数无效时信号显示为未知，60 秒后重试。
- 连接：允许多个客户端订阅实体，但同时只有一个语音客户端接收麦克风和唤醒词配置；HA 服务调用还要求该连接订阅服务。未完成握手的连接 60 秒后关闭；已连接客户端 60 秒无消息时发出心跳，再过 90 秒仍无消息则断开。当前 API 为明文，语音独占不等同于身份认证，只适合可信局域网。
- 语音和播放：追问沿用 HA 在 `INTENT_END` 返回的 `conversation_id`，新唤醒不继承上次会话。语音退订或断开时释放语音通道，不停止独立的音乐播放。
- 板级状态：蓝牙、灯环、提示音等开关和灯环亮度在缺失或读数无效时上报 `missing_state`，与关闭和亮度 0 区分。

## 离线回归

在仓库根目录执行。协议测试需要已有的 S1 Buildroot SDK 卷，并检查 `voice-music-assistant` 工作树的 HEAD 是否匹配[软件包锁定的提交](../package/linux-voice-assistant-cpp/linux-voice-assistant-cpp.mk)。更新兼容目标时可对照 `esphome/components/api/api.proto` 和 `api_connection.cpp` 核对消息、字段及版本。

```sh
sh tools/test-esphome-api.sh /path/to/voice-music-assistant
```

运行时回归需要 `aioesphomeapi`（已测 `46.25.0`）、本地 `cmcc-speaker-buildroot:local` 镜像、对应板型的 Buildroot ARM64 卷和已编译的语音程序。测试在断网容器中用空音频设备模拟 Wi-Fi、板级状态和按键唤醒。

```sh
python3 tools/test-esphome-runtime.py cmcc-s1 /path/to/cmcc-s1/linux-voice-assistant-cpp
python3 tools/test-esphome-runtime.py cmcc-sl1 /path/to/cmcc-sl1/linux-voice-assistant-cpp
```

运行时测试从对应的 Buildroot 卷读取动态库，请在该板构建结束后逐板运行。测试进程提前退出时，容器会把语音日志末尾输出到标准错误。2026-12-16 的一次并行联测中，S1 的状态刷新超时，SL1 在播放播报时发生段错误；两板随后各自连续四次单独运行通过。原因尚未确定，发布前仍需在实机上反复验证播放、播报切换和状态推送。

CMCC-S1 和 CMCC-SL1 只使用原厂「和苗 和苗」（`hemiaohemiao`）。公共补丁 `0027` 至 `0029` 清理旧模型选择，忽略 HA 的替换和清空请求，隐藏无效的三个灵敏度调节项。原厂 ARM32 检测程序不可用时不加载替代词。CMCC-MINI S1I 仍使用「小度小度」。

## 家庭语音（S1、SL1，实验功能）

音箱运行 `cmcc-web` 和 `linux-voice-assistant-cpp` 后，通过 HA 的 ESPHome 设备页配置。默认 Assist 流水线负责识别指令和合成回复。说话人识别只处理唤醒词。下面的声纹操作依赖电话键确认，SL1 的四键面板缺少该按键，录入和删除流程仍需适配。

1. 在设备配置里选「声纹成员」的成员1至成员8，点「开始录入声纹」。确保当前没有会话、麦克风开着、有持久存储。
2. 看「声纹状态」，30 秒内短按音箱电话键确认。90 秒内按提示说三次「和苗 和苗」，每次等进度更新再说。声音太轻或不一致要重说。录入时不会把这些样本当作普通指令提交给 HA。
3. 三句通过后才替换该槽位。可以取消、重录，或选中成员后点「删除所选声纹」并按电话键确认。录入须经本人同意。只在设置目录保存 `hemiao-voice-v1.json` 特征模板，文件权限 0600，未加密落盘。局域网 Native API 本身仍为明文。
4. 普通唤醒后，HA 的「当前说话人」异步更新为 `成员1` 至 `成员8` 或 `未知`。新唤醒先清空，成功识别后约 15 秒清空。按钮唤醒不识别，连续追问不重采声纹。建议用这个传感器**变为具体成员**的事件触发非敏感自动化，例如选择个人歌单；不要只在唤醒瞬间读取。识别不决定谁能发指令，禁止用作门锁、支付等授权依据。

采用固定唤醒词的分段频谱、基频和频谱变化模板，不是通用说话人神经网络。额外的 1.6 秒本机循环缓冲仅用于录入、有模板的识别或多机评分，常规声纹流程不保存原始音频。相似嗓音、混响、音乐和设备差异均可能造成误识或拒识。合成信号测试不能代表真人准确率。

**同一家庭多机协同（默认关闭）**：先为协调机保留一个固定的局域网 IPv4。在可信管理机用 `openssl rand -hex 32` 生成家庭独用密钥。每台音箱的持久设置目录 `/run/cmcc-config/voice-group.json` 配置相同 `coordinator` 和 `key`，文件设为 0600，只有协调机将 `leader` 置为 `true`。首次设置后重启各台音箱，放行组内 TCP 16054。以下地址和密钥是占位示例，不可直接使用：

```json
{"coordinator":"192.168.1.20","leader":false,"key":"替换为同一家庭的64位随机十六进制密钥"}
```

协调机的模板库为准。**首次配组会覆盖从机原有声纹，不合并**，建议先配组再录入。之后任一台可发起录入、重录和删除。确认录入后暂时抑制同组其他音箱抢答；模板变更约每 15 秒自动同步，离线设备需等重连。使用 AES-256-GCM 和双向随机挑战，设备间只传评分、操作和模板，不转发录音。加入家庭组的每台音箱都持有相同密钥，移除设备时应清理其模板并轮换密钥。

各台先在本机检测唤醒。协调机收集约 210 ms，按语音能量相对背景的差异、幅度和削波估分，同分先到者优先；仅获准的音箱响提示音并开启会话。窗口结束后抑制约 720 ms 的迟到候选。它估计的是清晰度，不测量距离。**配组后协调机离线或超时时不自行抢答**，可短按电话键单独发起。仅对同时听见的语音唤醒仲裁，不影响指定设备广播和计时器。

**交互选项**

- 播报或处理中再喊「和苗 和苗」中断旧轮次，新唤醒不继承上下文。同一台仍有 1 秒防重复保护。默认按 HA 要求追问，可选「自动追问 8 秒」；每次新唤醒最多额外自动追问 3 次，8 秒指等待开口而非限制语句长度。可调追问前延时，静音取消收音。
- 「耳语模式」默认正常。自动轻声按 HA 标记的有效语音段估算音量，远场低音量也可能触发；始终轻声可手动指定。仅降低当前 HA 回复流增益到 25% 并调暗说话灯效，不改变主音量，不合成专门的耳语音色。
- 「本地快速断句」默认关闭；收到 HA 的语音起点后，检测到至少 240 ms 人声及随后约 640 ms 低能量时提前结束输入。没收到起点时交给 HA。长停顿可能提前断句。
- 「房间声学校准」会播放扫频并保存测量结果，请先暂停音乐。独立「环形夜灯」在待机时使用暖色，服从灯光总开关、亮度和静音提示；SL1 只有单颗 RGB 灯。语音计时器和广播走 HA Assist。OTA 使用音箱 `#system` 页的机型与完整性校验流程，不是 HA 内一键刷写。[旧版过渡](transition.md)后需重新配置集成。

运行带家庭组服务的离线联测（在 `app/webui` 中执行，语音程序路径替换为对应板型）：

```sh
go test -race ./...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o /tmp/cmcc-household.test .
python3 ../../tools/test-esphome-runtime.py cmcc-s1 /path/to/s1/linux-voice-assistant-cpp --household /tmp/cmcc-household.test
python3 ../../tools/test-esphome-runtime.py cmcc-sl1 /path/to/sl1/linux-voice-assistant-cpp --household /tmp/cmcc-household.test
```

联测用原厂检测器协议桩和合成信号，覆盖三句录入、识别与删除、打断、连续对话、广播和计时器；仲裁和同步用 Go 并发及加密连接测试。发布前仍需实机验证多房间抢答、真人错认率、播放回声下的再唤醒、灯效与校准，以及两种镜像的空间和 OTA 回滚。

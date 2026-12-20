# 接口与数据设计

[工程手册](README.md) · [当前 OpenAPI 3.1](openapi.json) · [进程级测试](../../services/cmcc-sserverd/tests/s1.rs)

## 当前本机 HTTP v1

运行目录默认 `/run/cmcc-sserverd`，权限 `0700`。HTTP 监听其中的 `api.sock`，一个连接处理一个请求。只允许可信本地进程访问。Speaker OS 由 [Go 网关](../../app/webui/speaker_remote.go)提供以下八个同名路由，Rust 本身不监听 TCP。从 `s1rust.18` 起，根路径和 `/sl1` 直接提供 Go 内嵌管理页。默认镜像将 `/remote/` 重定向到根路径，浏览器保留旧书签的片段。实验服务包激活后可在 `/remote/` 使用其配套页面。页面资源不包含设备数据，启动时先检查 `GET /api/session`。从 `s1rust.17` 起，常规 S1 Speaker OS 采用以下登录策略。

| 持久配置 | 直连 USB | Wi-Fi |
| --- | --- | --- |
| `off`，默认 | 免登录 | 免登录 |
| `wifi` | 免登录 | 验证 PIN 或原有密码 |
| 旧版 `all` | 免登录 | 沿用原密码，界面显示为 `wifi` |

USB 要求本机地址和对端地址同时匹配，忽略转发头。常规系统忽略旧 `web-listen` 选项。无 NAND 的隔离试机镜像保留独立的 USB 限制。配网热点仅提供受限的配网流程。持久设置分区异常时不向 Wi-Fi 开放管理。

`POST /api/set-auth` 用 `name=wifi` 和字符串 `password` 设置 6–12 位数字 PIN，保留前导零。用 `name=off` 且不传密码关闭。设置成功后清空旧会话。新 PIN 以 bcrypt 哈希保存。Wi-Fi 通过 `POST /api/login` 创建会话，`POST /api/logout` 退出。需要登录且无有效会话时管理 API 返回 401。Web 采用 HTTP，仅在可信网络中使用。登录策略不改变 ESPHome 与 Sendspin 的开关。

网关单独提供 `GET /api/now-playing`、`GET /api/clock` 和 `GET /api/pairing`，供当前页面按需轮询。语音页使用 `GET /api/voice` 的 `wakeEngine`、`wakeWord` 和 `wakeMeter`，安装信息、检测状态和配置词分开呈现。

浏览器 PUT 要求 `Origin` 与 `http://` 加当前 Host 一致，携带 `X-CMCC-Request: 1` 和 `Content-Type: application/json`，正文最多 128 B。禁止额外查询参数，网关不会转发 Cookie、认证头或任意目标地址。网关 4 秒超时，Rust 不可达返回 `503 speaker_unavailable`，非法上游响应返回 `502 invalid_speaker_reply`。写入失败后先 GET，禁止自动补发。遥控器与语音页使用下表中的运行快照，语音页补充读取 `GET /api/voice`。以下 OpenAPI 对应 Rust 本机接口。

| 方法与完整路径 | 请求 | 成功返回 |
| --- | --- | --- |
| `GET /api/v1/health` | 无正文 | `service`、`version`、`api_version`、`model`，仅代表进程存活 |
| `GET /api/v1/device/capabilities` | 无正文 | 硬件通道与采样率信息、`features.volume`、`media_mute`、`microphone_mute`、`mcp_stdio` 等构建能力。`features.key_input` 表示 Rust 当前是否已打开 S1 按键设备 |
| `GET /api/v1/device/runtime` | 无正文 | `Runtime`，服务、固件、内核版本，系统内存、唤醒匿名内存及语音阶段 |
| `GET /api/v1/audio` | 无正文 | `AudioState`，包括媒体与麦克风静音 |
| `GET /api/v1/audio/events` | 无正文 | `AudioEvents`，最近 32 条音量和语音阶段记录，按写入顺序从旧到新 |
| `PUT /api/v1/audio/volume` | `{"percent":40}` | 操作后的 `AudioState`。0 静音，正数设置并解除媒体静音 |
| `PUT /api/v1/audio/mute` | `{"muted":true}` | 操作后的 `AudioState`。不切换麦克风 |
| `PUT /api/v1/audio/microphone` | `{"muted":true}` | `true` 静音，`false` 开麦，返回已确认的 `AudioState`。保留媒体与恢复音量 |

S1 上的 `CMCC Mic Capture Switch` 来自 [ALSA softvol 配置](../../boards/cmcc-s1/rootfs-overlay/etc/asound.conf)，作用于经过 `cmcc_capture_gate` 的 PCM 路径。接口确认的是应用采集门和 ALSA 控件状态，无法证明麦克风已物理断电或所有原始硬件采集入口都已关闭。隐私验收还需检查静音后的音频内容和网络上行。

麦克风控制经 Go 网关进入 Rust，再由同一份板端状态串行提交。Go 先关闭采集门，Rust 写入并读回 ALSA。仅在开麦成功后才解除采集门。写入失败或收到矛盾回执时返回 `503 audio_unavailable`。只用 GET 重新核对，不自动重发。`micMuted=true` 且临时字段 `micPending=true` 表示采集已暂停，硬件静音尚未确认。实验版 Vue 此时只提供重新静音，常规开麦要单独确认。`micPending` 不写入持久设置，恢复正常后省略。MCP 没有麦克风写入工具。

`AudioEvents` 只在 Rust 混音器运行时可用。HTTP 线程尝试复制内存记录，释放锁后生成 JSON。混音器未启动或正持有锁时返回 `503 events_unavailable`。网关沿用诊断下载权限。采用与网页相同的可选 PIN 策略。请求和响应均不缓存，网关限制响应正文为 4096 字节。

- `events` 按写入顺序包含 0–32 项。`truncated=true` 表示有更早的记录被覆盖。`atMs` 是设备 UTC Unix 毫秒，系统对时可能产生跳变。语音记录仅有 `atMs` 与 `phase`。
- 媒体记录含 `atMs`、`source`、`before`、`after`、`failed`。按键另含 `heldMs`。网页按记录顺序倒排，并转换为浏览器时区。`failed=true` 表示没有获得硬件写入确认，前后值均为上次提交值。
- `web` 是旧版网页，`sserverd` 表示设备 API 入口。从 `s1rust.9` 起，`esphome` 和 `sendspin` 分别表示卫星内的两条协议路径，`tr-volume` 表示旧的本地音量工具入口。从 `s1rust.21` 起，`local-voice` 表示本地口令调档。其余来源为 `airplay`、`bluetooth`、`socket`、`key-114` 和 `key-115`。这些标签不能识别具体用户。诊断内容不包括 IP、音频或文本转写。

[运行快照](../../services/cmcc-sserverd/src/runtime.rs)的 `version`、`firmware`、`kernel` 分别标识 Rust、系统和内核。`totalKiB` 和 `availableKiB` 取自 `MemTotal`、`MemAvailable`。`kwsAnonKiB` 是当前唤醒进程的 `RssAnon`，不含文件映射或共享库。停用后或无法验证时返回 `null`，不能按零处理。`voicePhase` 为 `idle`、`listening`、`thinking`、`speaking`、`error`、`muted` 或 `offline`。进程、静音标志与内存分别读取，切换期间可能短暂不一致。接口不提供音频、转写原文或进程清单。

`AudioState` 在 40% 媒体静音时的示例为 `{"level":0,"percent":40,"step":5,"mediaMuted":true,"micMuted":false}`。UI 用 `level` 表示可听百分比，用 `percent` 记录恢复值。`step` 是按键位置。实际混音器增益另按曲线计算。旧接口和新接口的大小写保持各自约定。

PUT 使用 `application/json` 和明确的 `Content-Length`，拒绝分块请求。请求头最多 2048 字节和 16 个字段，正文最多 128 字节。只接受规定字段，百分比使用 0 到 100 的整数字面量。每次流读取和写入超时为 2 秒，Go 数据报收发超时各 3 秒。这些时间不构成端到端总时限。

| 状态 | 机器码 | 客户端动作 |
| --- | --- | --- |
| 400 | `invalid_request` | 修正 JSON、字段或值 |
| 404 | `unknown_route` | 核对版本和能力 |
| 405 | `method_not_allowed` | 使用契约定义的方法 |
| 413 | `request_too_large` | 缩小请求，迁移大文件使用专用入口 |
| 415 | `expected_json` | 修正内容类型 |
| 503 | `runtime_unavailable` | 无法核实系统内存或版本，清除过期数据，不影响其他接口 |
| 503 | `audio_unavailable` | 写操作可能已发生，恢复后先 GET 读回，禁止按键式重放 |

失败正文统一形如 `{"error":"audio_unavailable"}`。本地只读探活可以在[开发机启动](../../services/cmcc-sserverd/README.md)后执行。以下示例要求显式指定开发目录。

```sh
curl --unix-socket "${CMCC_SSERVERD_RUN_DIR:?}/api.sock" http://localhost/api/v1/health
curl --unix-socket "${CMCC_SSERVERD_RUN_DIR:?}/api.sock" http://localhost/api/v1/device/capabilities
```

### 可选 MCP stdio

当前协议标识 `2025-11-25`。先完成 `initialize` 和 `notifications/initialized`，再 `tools/list` 和 `tools/call`。单行含换行最多 8192 字节。`speaker_get_audio` 接受空对象，`speaker_set_volume` 接受与 HTTP 一致的 `percent`。工具成功返回文本化 JSON。参数错误使用 JSON-RPC `-32602`，后端不可用使用工具结果 `isError=true`。无录音、任意命令、SSH 或安装工具。

当前两个入口通过 [Backend](../../services/cmcc-sserverd/src/audio.rs) 调用 [GoAudio](../../services/cmcc-sserverd/src/audio/legacy.rs)。Speaker OS 中独立 stdio 工具只走本机命令，硬件写入权由常驻进程持有。HTTP、MCP 与实体键不各自缓存主音量。

## 当前板端 IPC 兼容表

| 地址或文件 | 方向 | 数据与约束 |
| --- | --- | --- |
| `/run/cmcc-sserverd/mixer.sock` | Go → Rust，Unix 流 | [单帧协议](#s1-混音器协议)处理启动、媒体、麦克风、语音阶段及历史快照。每连接一帧，写入前丢弃对端已完全断开的请求 |
| `/run/cmcc-s1-mixer.lock` | S40、Rust 或普通版 Go | 非阻塞独占锁，进程退出释放。S40 初始化后释放，正式写入者持有至退出 |
| `SOCK_SEQPACKET` 子进程 fd 0 | C++ ↔ `cmcc-kws` | 每包 512 字节，断流复位 `R`，唤醒 `W`，心跳 `P`。详见[回放说明](../../services/cmcc-kws/README.md) |
| `/run/cmcc-kws.pid` | KWS → Rust | 模型就绪后写入 tmpfs。只作提示，读取内存前核对 `/proc/<pid>/exe`，异常退出后忽略失效记录 |
| `/run/cmcc-media-volume.sock` | 本地客户端 → Go，Unix 数据报 | `state`、`sync`、`volume-percent N`、`volume-scale N 100`、`media-mute 0/1`、`mic 0/1`。回复状态或 `error`。Rust 适配器只使用查询、百分比和媒体静音，回复上限 512 字节 |
| `/usr/bin/tr-volume` | 本地音量客户端 | `set N`、`mic 0/1`、`sync`。升级需兼容已有命令行和退出码。启动脚本保留 `sync`。`s1rust.9` 卫星的媒体操作改用 `L1`，麦克风切换沿用文本数据报 |
| `/run/cmcc-mic-muted` | Go → C++ | 文件存在表示软件收音已关闭。卫星主动解静音时使用独立的 Unix 数据报地址，最多等待 3 秒。仅接受不超过 512 字节、无 `error` 且含布尔值 `micMuted=false` 的回复，并复查标志确实不存在。读取出错保持静音 |
| `/tmp/lva-control.sock` | 板控 → C++ | `CMCC_VOLUME_STATE:level,percent` 为回报。`CMCC_WAKE`、`CMCC_ESPHOME:0/1`、`CMCC_SENDSPIN:0/1` 为命令。音量回报不触发另一轮写入 |
| `/run/cmcc-ha-board.sock`、`/run/cmcc-ha-board.json` | C++ → 板控命令，板控 → C++ 快照 | 灯环、蓝牙、提示和状态。缺少值保持未知，避免当作关闭 |
| `/run/cmcc-ha-data/voice-state`、`array.sock` | C++ → 板控 | 语音阶段和阵列测量信息。保持版本和包长校验，校准临时文件按任务清理 |
| `/run/cmcc-household.sock`、`/run/cmcc-ha/household.sock` | 现有 Go 家庭组 ↔ C++ | 兼容旧录入和识别时由专用模块处理。中央声纹迁移后停用旧复制功能 |

### 卫星媒体命令

从 `s1rust.9` 起，C++ 向 `/run/cmcc-media-volume.sock` 发送一次非阻塞 Unix 数据报。每帧恰好 5 B，前四字节为 ASCII，末字节为无符号整数。没有行尾符、请求序号或内联响应。

| 字节偏移 | 字段 | 有效值 |
| --- | --- | --- |
| 0–1 | 协议版本 | `L1` |
| 2 | 入口 | `E` 为 ESPHome，`S` 为 Sendspin |
| 3 | 操作 | `V` 绝对音量，`M` 媒体静音 |
| 4 | 参数 | `V` 为 0–100，`M` 为 0 或 1 |

[Linux 接收端](../../app/webui/s1_satellite_linux.go)启用 `SO_PASSCRED`。发送 PID 必须与 `/run/cmcc-ha/voice.pid` 相符，`/proc/<pid>/exe` 必须指向 `/usr/bin/linux-voice-assistant-cpp`。未核实、截断、越界或带额外数据的卫星帧均被拒绝。进程身份只能确认来自哪一个卫星进程，入口由该进程标注，不能确定具体 HA 用户。按键与麦克风均不接受此帧。旧固件可能把两种协议都记录为 `tr-volume`。

网关转为私有 `P` 帧，在 Rust 确认后通过 `CMCC_VOLUME_STATE` 同步。卫星不把发送成功当作写入成功，未收到回报也不重试。

### S1 按键通知

从 `s1rust.16` 起，[Rust 读取器](../../services/cmcc-sserverd/src/audio/policy/contacts/linux.rs)通过 `/run/cmcc-media-volume.sock` 发送单向 Unix 数据报。只发送一次，接收方缺席或队列已满时丢弃。每帧 16 字节，多字节字段为小端无符号整数。

| 字节偏移 | 字段 | 约束 |
| --- | --- | --- |
| 0–1 | 协议版本 | ASCII `K1` |
| 2 | 类型 | 0 暂时抑制方向灯，1 已确认的按键动作 |
| 3 | Linux 键码 | 114 音量减，115 音量加，164 播放，169 电话，248 麦克风 |
| 4–7 | 持续毫秒 | 类型 0 必须为 0，类型 1 最少 55 |
| 8–15 | `CLOCK_MONOTONIC` 毫秒 | 触点时间或释放后的 75 ms 稳定窗口结束时间，延迟处理时仍保留原时间 |

[网关](../../app/webui/s1_keys.go)核对 Linux 发送凭据、S48 记录的 PID 和 `/proc/<pid>/exe` 对应的实际文件。程序必须来自内置路径或当前激活的服务槽。拒绝未来时间、超过 750 ms 的消息及非递增的动作时间。入队后执行前再次核对时间。手势映射和业务动作复用 [Go 现有逻辑](../../app/webui/speaker_keys.go)。普通固件不启用 K1。按键来源说明设备上报了有效接触，无法证明具体是谁触碰。

### S1 混音器协议

`cmcc-sserverd 0.1.8` 与[配套 Go 网关](../../app/webui/s1_mixer.go)使用同一版[私有协议](../../services/cmcc-sserverd/src/audio/policy/wire.rs)。两端需一起更新。命令和操作码是单字节 ASCII，其余字段默认是无符号单字节，布尔值为 0 或 1。客户端发完一帧后半关闭写端，读到 EOF 并验证响应长度。截断、尾随数据、旧的两字节 `V` 直写与未知命令均不能操作硬件。失败返回 `-` 或断开，调用方不补发。

| 请求字段，按发送顺序 | 长度 | 成功响应与作用 |
| --- | ---: | --- |
| `B percent saved_step media_muted initial` | 5 B | 恢复保存值、旧增益或开机覆盖值，写入一次并返回媒体状态。0 表示没有该百分比、档位或覆盖值 |
| `P percent media_muted source op value held_ms` | 10 B | 按上次提交的 1–100 非零百分比和静音位计算，变更时写入并读回，返回媒体状态。`held_ms` 为小端 u32 |
| `M muted` | 2 B | 写入麦克风双通道开关，确认后回 `+`。软件收音门由 Go 单独维护 |
| `F phase` | 2 B | 记录语音阶段后回 `+`，无音量命令或声卡操作。0–5 依次为 offline、idle、listening、thinking、speaking、error |
| `H 1` | 2 B | `+ count` 后跟 0–32 条按写入顺序排列的 16 B 记录，最多 514 B |

`B` 与 `P` 成功回复 5 B 的 `+ level percent step media_muted`。`level` 为静音时的 0 或 `percent`，`step` 按 1–12 校验。麦克风状态独立保留。`P` 的 `V` 设置 0–100%，`S` 选择旧界面从 0 起算的 12 档，`M` 设置媒体静音。这三种操作的时长必须为 0，来源 1–6 依次为 web、sserverd、tr-volume、socket、airplay、bluetooth。来源 7 和 8 为 esphome、sendspin，只能提交 `V` 或 `M`。从 0.1.8 起，来源 9 为 local-voice，只允许 `J`，值 0 降一档，1 升一档，时长必须为 0。详见[本地口令](voice-21.md)。仅 `K` 接受键号 114 或 115 作为来源，要求 `value=0` 且至少 55 ms。网页、MCP 和公共数据报均不能提交 `K`。

每条历史按顺序存 UTC 毫秒 LE64、按住毫秒 LE32、来源、操作前音量、操作后音量、失败位。语音阶段来源为 `128 + phase`，时长、音量和失败位均为零。失败时保留原提交值，绝对值重复上报不占记录。Go 等待控制应答最多 2.5 秒，阶段记录最多 40 ms，读历史最多 500 ms。阶段记录尽力发送，丢失不影响控制。诊断快照不包含录音、请求正文、原始地址或说话人身份。

## 后续 HTTP 设计草案

下表省略 `/api/v1` 前缀。接口未实现，不能作为已上线能力。权限列描述后续路由开放时的目标访问范围。先冻结每一批请求和响应示例并添加测试，再写入 OpenAPI。`GET` 只读，`PUT` 设置指定值，`POST` 发起动作。上传、订阅和慢任务需要单独的连接及资源限制，不能复用当前 128 字节控制正文限制。

| 阶段 | 方法与路径 | 最小数据约定 | 权限 |
| --- | --- | --- | --- |
| M2 | `GET /ready` | `audioReady`、`persistent`、`owner` 和依赖可用性。后端未就绪返回 503 | 本机 |
| M2 | `GET /state`、`GET /events` | 同一启动代次的状态快照与 SSE 增量。订阅中断按游标续接 | 已登录只读 |
| M2 | `PUT /audio/microphone` | `{"muted":true}`，硬件确认后才显示已生效 | 获授权的设备控制 |
| M2 | `GET /diagnostics/audio` | 返回最近 32 条脱敏记录和丢失计数 | 管理员或 USB 恢复入口 |
| M3 | `POST /sessions`、`DELETE /sessions/current` | 建立或注销管理会话。会话凭据不进入事件或日志 | 受限登录入口或当前会话 |
| M3 | `GET /voice`、`GET /integrations`、`PUT /integrations/{id}` | `id=esphome` 或 `sendspin`，`{"enabled":true}`。区分 `enabled`、`listening`、`connected` | 读取状态或管理员修改 |
| M3 | `GET /player`、`POST /player/commands` | `{"source":"radio","action":"pause","generation":8}`，过期代次拒绝执行 | 播放控制 |
| M3 | `GET /music/items`、`PUT /music/share` | `source`、目录 ID、分页游标。账号和密码不回显，变更先试连 | 播放控制或管理员 |
| M3 | `GET/PUT /ring`、`GET/PUT /audio/eq` | `enabled`、`brightness` 或十段 `bandsDb`。提交前验证范围和组合 | 设备控制 |
| M3 | `GET /alarms`、`POST /alarms`、`DELETE /alarms/{id}` | `time`、`repeat`、`enabled`，取值与旧闹钟兼容 | 设备控制 |
| M3 | `POST /voice/calibrations`、`GET /jobs/{id}` | `{"type":"room"}` 或 `orientation`。返回 `202` 与 `jobId` | 管理员，明确有声确认 |
| M4 | `PUT /network/wifi` | 配网入口只接收网络设置，凭据只写。切网前返回任务 ID | 首次配网或管理员 |
| M4 | `POST /updates/{kind}/stage`、`POST /updates/{kind}/confirm` | `kind=system` 或 `service`。流式上传，确认时绑定事务 ID 和包摘要 | 管理员再次确认 |
| M5 | `POST /household/enrollments`、`DELETE /household/members/{id}` | 返回中心的短期任务 ID。录入和删除都需本人同意和物理确认 | 家庭管理员 |

目标错误扩展为未登录 401、越权 403、资源冲突 409、版本不匹配 412 和过载 429。条件写入使用 `If-Match`，新旧客户端均按成功后的状态更新。非幂等任务携带 `Idempotency-Key`，同账户同键同正文返回原任务，不同正文拒绝。固件事务需要跨重启持久化，普通任务仅短时缓存。所有接口变更保持同一主版本的已有请求含义和响应字段兼容。

### 事件和配置

目标 `GET /state` 同时给出 `bootId` 与最新 `seq`，再从该游标订阅。每次板控进程重启生成新的 `bootId`。`seq` 在同一代内递增，`revision` 表示音频状态版本。重复、过期或来自旧代的事件不能执行命令。缓存不足或代次变化时返回 `resync`，客户端重新取快照。SSE 用独立非阻塞连接，不能占住当前单请求线程。

```json
{
  "bootId": "demo-boot-3",
  "seq": 108,
  "type": "audio.changed",
  "revision": 21,
  "source": "key",
  "data": {"level":42,"percent":42,"step":5,"mediaMuted":false,"micMuted":false}
}
```

事件建议覆盖 `audio.changed`、`voice.phase`、`player.changed`、`integration.changed`、`job.changed` 和 `resync`。管理员诊断单独包含 `keyCode`、`heldMs`、前后值、相邻语音阶段、结果和单调时钟。边界键记录保持 `revision` 不变。连接审计单独限长，记录接入渠道、时间、认证结果和会话标识。若需记录来源地址，仅在授权诊断中保留短期数据，导出默认脱敏。

配置延续 `/run/cmcc-config` 与 `audio.json` 的五个字段。旧 `step` 缺失时先按原增益表找最近值。多次写入沿用 600 ms 合并窗口，写临时文件、同步、改名后同步目录。内存已生效而磁盘写入失败时保留当前音量并报告未保存。升级引入新结构前提供版本、只读预检和向后兼容的快照。主音量、媒体与麦克风静音之外的事件、游标、临时增益和人物识别结果不写入 `audio.json`。

### S1 蓝牙接收状态（.24）

Go 网关的 `GET /api/state` 在 `media.bluetooth` 中可返回 `codec` 字符串和 `sampleRate` 整数（Hz）。它们对应所选 BlueALSA A2DP 接收 PCM 的 Codec 和 Sampling 属性。当前设备无相应 PCM、设备不匹配或读取失败时省略字段。界面以空值表示未知，不推定为 SBC。此接口不修改手机或音箱的协商偏好。

### S1 管理页诊断与校准恢复（.25）

沿用网关管理会话、同源检查和 `X-CMCC-Request: 1`，请求类型为 `application/json`。仅在 S1 Speaker OS 启用。

- `POST /api/key-sample` 传入 `{}`。每 40 ms 从板载 IIO 电压通道 0 读取一次，100 个样本后停止。返回每个样本的 `elapsedMs` 和 `raw`。仅当 `scaleMv` 大于 0 时，原始值乘以该系数得到毫伏。一次只允许一个请求。断开即取消，无后台采样，不写入存储，不拦截原按键。诊断导出另含最近 32 条播放与非音量键事件，`gesture=ignored` 表示未派发动作。
- `POST /api/voice-restore-calibration` 只接收 `GET /api/voice` 中的 `microphoneMap`、`roomRounds` 和 `profile`。四个通道必须为 0–3 的排列，要求三轮汇总、延迟 0 至不足 125 ms、直混比 −100 至 40 dB。已有校准时需另传 `replace: true`。与测量互斥，拒绝未知字段。复用本机原子落盘和几何发布，不播放扫频音。双唤醒词单独通过 `POST /api/voice-wake` 写入，等 `wakeApplied` 为真后再核对两个词。
- 口令检测开始时带轮次标识发送 `H`，提示音结束后发送同轮次的 `E`。无提示音时沿用 `B` 开始。网关收到的 `V1` 动作 `B/C` 分别为打开和关闭蓝牙。`F1` 携带的诊断码不会进入控制路径。详见[第二十五版](voice-25.md)。

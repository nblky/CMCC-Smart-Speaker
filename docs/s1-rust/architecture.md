# 系统架构与控制权交接

[工程手册](README.md) · [流程](flows.md) · [接口](interfaces.md)

## 普通固件与代理测试

```mermaid
flowchart LR
  UI[现有网页] -->|HTTP| GO[Go cmcc-web]
  KEY[Linux 输入事件] --> GO
  HA[Home Assistant] <-->|ESPHome 6053| VA[C++ 语音服务]
  MA[Music Assistant] <-->|Sendspin 8928| VA
  VA -->|tr-volume set| GO
  GO -->|CMCC_VOLUME_STATE| VA
  GO --> MIX[ALSA 主音量]
  TEST[Rust 开发进程] -.->|可选 Unix 数据报| GO
```

`cmcc-web` 同时管理设备、页面和设置。`linux-voice-assistant-cpp` 实现 ESPHome Native API。HA 通过该协议建立语音卫星，Sendspin 在同一进程中独立启停。`tr-volume` 由 `cmcc-web` 兼任。普通固件不自动启动 Rust，代理模式用于兼容测试。Go 仍为主音量的唯一写入者。

现有启动顺序可从 [S38 数据卷](../../boards/cmcc-s1/rootfs-overlay/etc/init.d/S38cmcc-s1-data)、[S39 USB](../../boards/cmcc-s1/rootfs-overlay/etc/init.d/S39cmcc-s1-usb)、[S49 Web 与联网](../../boards/common/rootfs-overlay/etc/init.d/S49cmcc-web)、[S96 语音](../../boards/common/rootfs-overlay/etc/init.d/S96cmcc-ha) 和 [S99 诊断](../../boards/common/rootfs-overlay/etc/init.d/S99cmcc-diagnostics) 追踪。S96 等待音量 socket 和 PulseAudio 就绪，随后执行 `tr-volume sync`。切换时要保留这个启动条件。

## Speaker OS 候选镜像

```mermaid
flowchart LR
  UI[Go 内嵌管理页] -->|同源 HTTP| GW[Go 网关]
  GW -->|api.sock| R[Rust HTTP]
  R -->|按需读取| P[版本、语音阶段与进程内存]
  R -->|媒体数据报| S[Go 状态提交和持久化]
  K[ADC 实体键] -->|evdev| M
  M -->|K1 单向通知| S
  RX[播放接收器] --> S
  HA[HA Assist] <-->|ESPHome| C[C++ 语音卫星]
  C <-->|处理后 PCM 和命中| W[开麦时单实例 sherpa-onnx]
  C -->|L1 媒体音量与静音| S
  C <-->|麦克风命令与状态数据报| S
  S -->|CMCC_VOLUME_STATE| C
  S -->|mixer.sock| M[Rust 音量策略与混音器线程]
  M -->|记录来源和结果| H[32 条 RAM 事件]
  GW -->|请求诊断快照| M
  M -->|ioctl 写入并读回| A[ALSA 主音量与麦克风]
```

图中的两个 Rust 模块属于同一个 `cmcc-sserverd`，两个 Go 模块属于同一个 `cmcc-web`。网关等待 API 时不持有板控锁，混音器工作线程接收私有控制帧和按键事件，计算调档与增益，按需执行一次写入和双通道读回。它通过非阻塞数据报向 Go 通知按键，不等待响应。这样处理能避免写请求相互等待。语音 PCM 不经过 Rust、Go 网关或浏览器。运行快照由 Rust 按需读取有限长度的本地文件，不扫描进程，不增加轮询线程。

[S40](../../boards/cmcc-s1/rootfs-overlay/etc/init.d/S40cmcc-s1-audio) 在启动锁内完成路由初始化并置零媒体、关闭收音。[S48](../../boards/cmcc-s1/speaker-os/S48cmcc-sserverd) 启动 Rust 的 `--s1-mixer` 模式。S49 创建媒体数据报并恢复设置。`/etc/cmcc-s1-rust-mixer` 由镜像选择写入者，Rust 失联时 Go 不自动抢占。S96 保持原有音频就绪条件。Go 仍管理按键业务分发、设置、灯环、联网及报告导出。

从 `s1rust.16` 起，Rust 用同一线程等待混音器连接和 [evdev 输入](../../services/cmcc-sserverd/src/audio/policy/contacts/linux.rs)。设备连接且无手势时无限期等待，不定时扫描。设备丢失会清除触点，`features.key_input` 变为 `false`，首次等 500 ms 重新搜索，连续失败后间隔加倍，最长 30 秒。媒体和麦克风控制继续工作。S48 停止时还要核对两把文件锁，避免旧进程正在关闭设备时过早启动下一实例。独立服务更新必须具备 [K1 按键协议](interfaces.md#s1-按键通知)，有按键设备时还要求成功打开它。

从 `s1rust.8` 起，S1 的过渡网关在主进程设置 `GOMAXPROCS=2` 和 `debug.SetMemoryLimit(10 << 20)`，保留默认 GC 比例。设置仅在 `rustMixer` 镜像的常驻进程中生效，其他板型、语音引擎和独立命令行入口不受影响。内存目标作用于 Go 运行时管理的内存，需单独测量实际 PSS。

`s1rust.9` 的 [C++ 卫星](../../package/linux-voice-assistant-cpp/0033-s1-board-media-commands.patch)直接发送 5 字节 `L1` 数据报。每次 ESPHome 或 Sendspin 调档都省去一次 `tr-volume` 进程启动。[网关](../../app/webui/s1_satellite_linux.go)根据内核提供的发送进程凭据、语音 PID 文件和可执行文件路径核实来源。卫星只在收到 `CMCC_VOLUME_STATE` 后更新已确认音量，重载语音配置时跳过旧音量。协议入口只能帮助排查路径，不能识别具体控制人。

`0.1.7` 的混音器线程使用[私有帧](interfaces.md#s1-混音器协议)里的当前百分比和媒体静音位进行计算。Go 在同一把锁内检查版本、提交已确认的结果并安排保存。Rust 不跨请求缓存当前音量。重启 Rust 会丢失最近 32 条事件，下一条命令仍可从 Go 的已提交值计算。重启 Go 会按上次落盘设置重新初始化，600 ms 合并窗口内尚未保存的改动可能丢失。

静音时 `cmcc-kws` 和模型一起释放，C++ 保留 HA 连接、唤醒词配置和媒体播放。HA 的麦克风开关通过 C++ 直接向 Go 发送本地数据报。解静音要求本次请求获得正确状态，且本机软件静音标志已清除。板控状态轮询不回发写命令。见[静音时序](flows.md#麦克风静音和恢复)。

### S1 语音服务的资源边界

从 `s1rust.10` 起，仅 Speaker OS 的 S1 构建打开 `CMCC_S1_PROTO_LITE` 和 `CMCC_S1_HA_ONLY`。[Protobuf Lite](../../package/linux-voice-assistant-cpp/0034-s1-lite-protocol.patch)使用 ESPHome 2026.12.1 的两份正式协议定义，仅编译消息实现。链接时移除未用分段，目标树保留 `libprotobuf-lite`。[HA 后端](../../package/linux-voice-assistant-cpp/0035-s1-ha-speech.patch)移除本地 Whisper、SanoTTS 和模型下载任务。旧偏好保留在原文件中，启动后忽略本地后端和语速。HA 负责选择 STT、对话与 TTS，RK3588S 上的 Qwen3-ASR 只做转写。HA 断线时本地唤醒检测与物理按键仍可独立运行，网络对话需等连接恢复。

`s1rust.11` 将[单路检测统计](../../package/linux-voice-assistant-cpp/0036-s1-primary-wake-meter.patch)绑定到现有采集对象。检测器处理一路 AEC 后语音，只使用主路槽位。四个方向槽位留给兼容协议，不启动额外模型或录音流。`WAK4` 的确认帧、命中数和发送错误供诊断使用，不能据此认定说话人身份。

`s1rust.13` 使用[按图编译的 ONNX Runtime](../../services/cmcc-kws/README.md#s1-专用的-onnx-runtime)。完整的 ONNX 解析和图优化只在构建机执行。S1 仅保留一个 CPU 推理线程、三个 ORT 图和 3,987,160 B 的运行库。更新模型时应把图、算子清单、运行库及检测器作为一组验证和回退。唤醒规则可以复用同一模型，增加声纹或其他模型前需单独验证算子与资源预算。

## 目标部署

```mermaid
flowchart TB
  subgraph S1[CMCC-S1]
    WEB[静态遥控器或其他前端] --> EDGE[受控 Web 入口]
    EDGE -->|版本化 API| CTRL
    MCP[可选 MCP stdio] -->|本机 IPC| CTRL
    KEYS[按键和板级驱动] --> CTRL
    CTRL[cmcc-sserverd 单一控制进程] --> HW[主音量 / 麦克风 / 灯环 / 设置]
    RX[蓝牙 / AirPlay / DLNA] <-->|命令与状态| CTRL
    VA[C++ 音频与语音卫星] <-->|控制和状态| CTRL
    MIC[四麦和回声参考] --> VA
    VA --> PCM[播放与回采]
    RX --> PCM
    CTRL -->|受限任务| INST[按需启动的更新工具]
  end
  VA <-->|ESPHome Native API| HA[HA Assist]
  VA <-->|Sendspin| MA[Music Assistant]
  HA <-->|Wyoming STT| ASR[RK3588S Qwen3-ASR]
  HA <-->|Wyoming TTS| TTS[可选 Matcha-TTS]
  HA -->|成员及房间偏好| MA
  VA -.->|获同意的本轮声音片段| ID[家庭声纹服务 待实现]
  ID -.->|本轮成员或未知| VA
```

图中 Web 入口、命令处理和板级适配是逻辑模块。计划共用一个 Rust 常驻进程。用户浏览器加载静态资源，设备不运行前端构建环境。音频采集、参考回路、AEC、波束处理、唤醒、播放流增益和 HA 会话留在原有音频路径。S1 的[板配置](../../boards/cmcc-s1/rootfs-overlay/etc/default/cmcc-web)为 10 路采集容器，参考通道 8、9，四个物理麦克风。HTTP、MCP 和事件历史均不传输连续 PCM。

## 状态归属

| 状态 | 迁移后负责方 | 能发送命令的入口 | 回报及故障处理 |
| --- | --- | --- | --- |
| 主音量、恢复百分比、媒体静音 | Rust 音量模块 | 本地键、前端、受限工具、HA、各接收器 | 板端成功后回报。接收方只更新镜像，重连读取板端值 |
| 麦克风静音 | Rust 板控及现有硬件开关 | 物理键、授权管理页、已启用的 HA 控制 | 关闭时停止上传、取消待录入并熄灭收音指示。无法确认开关时阻断上行 |
| 对话轮次、播报与临时压低音乐 | C++ 语音服务 | 本地唤醒、电话键、HA 推送 | Rust 只观察阶段。结束或断连按轮次解除压低，不回写主音量 |
| 当前播放源、暂停和恢复权 | Rust 的播放协调模块，接收器执行 | 用户、播放器、闹钟、语音 | 对照源与播放代次，只恢复仍有效的源。用户手动停止后保持停止 |
| 灯环 | Rust 灯效模块 | 语音阶段、按键反馈、用户设置 | 保留本机复位、隐私、语音、音量、待机优先级，按可见状态刷新 |
| 语音卫星、实体标识、协议会话 | C++ 与 HA | HA ESPHome 集成 | 保留设备标识与实体键。禁用 ESPHome 时本地按键仍工作 |
| 家庭成员、偏好 | 家庭声纹中心保存模板，HA 映射 `person.*` | 用户同意并物理确认录入 | S1 仅持有本轮结果。超时、未知或冲突走公共偏好 |
| 固件和服务包 | Recovery 与独立安装工具分工 | 授权管理员 | 持久化一次升级事务，不能并发安装。详见[升级方案](updates.md) |

## 模块结构与依赖

下表区分首轮代码和后续设计。模块名描述职责，按实际需求拆文件，避免预建空工程。

| 模块 | 代码或计划 | 约束 |
| --- | --- | --- |
| `main` | [入口](../../services/cmcc-sserverd/src/main.rs) | 校验板型与运行目录，按构建和启动模式装配后端 |
| `http`、`mcp` | [HTTP](../../services/cmcc-sserverd/src/http.rs)、[MCP](../../services/cmcc-sserverd/src/mcp.rs) | 前者走私有 UDS，后者按需运行。共用类型化音频命令，不拼 shell 命令 |
| `audio` | [音频边界](../../services/cmcc-sserverd/src/audio.rs) | 统一命令、状态和后端接口。HTTP 和 MCP 适配器访问 Go 状态，独立的 [ALSA 写入线程](../../services/cmcc-sserverd/src/audio/mixer.rs)使用[增益曲线](../../services/cmcc-sserverd/src/audio/gain.rs)与 [S1 控件校验和双通道读回](../../services/cmcc-sserverd/src/audio/mixer/alsa.rs) |
| `audio::policy` | [音量计算](../../services/cmcc-sserverd/src/audio/policy.rs)、[按键](../../services/cmcc-sserverd/src/audio/policy/contacts.rs)、[诊断](../../services/cmcc-sserverd/src/audio/policy/history.rs) | 已在混音器线程执行。启动迁移、媒体静音、绝对值去重、按键调档、失败记录共用此策略。触点过滤在 ARM64 Linux 生效，模拟板只编入测试 |
| `board::s1` | [模拟后端](../../services/cmcc-sserverd/src/audio/policy/simulated.rs)，灯环迁移待开发 | 模拟输入覆盖后端离线、写入失败、版本冲突和通知丢失。候选镜像已由 Rust 独占主音量与麦克风写入 |
| `state`、`events` | 计划 | 后续迁移状态版本和通知队列。媒体诊断历史已在 Rust。通知失败不能撤销已完成的硬件动作 |
| `config`、`jobs` | 计划 | 合并写设置，慢操作按需运行。升级、校准、配网各有排他和超时规则 |
| `bridge`、`web` | 计划 | 兼容 C++ 和接收器 IPC，执行 Web 身份校验，分发已打包静态资源 |

### 运行模型

候选镜像有 HTTP 和混音器两个线程。HTTP 单线程顺序处理，单个慢连接可拖延其他请求。按键读取已与 HTTP 隔离，Go 使用容量为 8 的按键队列。届时若媒体线程忙，超过时效的动作直接丢弃。慢任务在有需要时使用有限的工作线程或现有工具进程。不得让网络超时、文件同步或 TTS 等待挡住本地静音。

初始设计建议最多 32 条待处理命令。滑杆同一来源的连续绝对值只保留最新待处理值，已应答的操作不能被丢弃。按键按释放顺序处理，麦克风关闭有单独的优先通道。慢订阅者丢失通知时应重新读取快照。队列饱和时拒绝普通新请求并记计数，禁止无界增长。实际容量据压力测试修订。

## 技术决策记录

| 决策 | 原因 | 代价与重新评估条件 |
| --- | --- | --- |
| D01 仅适配 S1，Rust 单进程板控 | 内存和存储有限，先消除重复硬件写入 | 板型差异留在适配器。第二台机型接入前检查接口是否通用 |
| D02 保留 C++ 的 ESPHome 和 Sendspin | 复用当前实体、打断、回采及音乐同步 | 需要维护 IPC。以整机测量判断后续是否合并 |
| D03 先支持本机 HTTP，MCP 按需编译 | 可独立更换网页和工具，关闭时没有 MCP 监听器 | 浏览器需要授权入口。MCP 独立进程在接管后只作客户端，禁止成为第二个板控 |
| D04 语音识别和合成由 HA 编排 | 复用 RK3588S，减少音箱模型占用 | 网络中断时保留本机功能。禁止把断网语音排队到恢复后执行 |
| D05 保留 Go 诊断作比对 | 可复用调档与隐私回归样例 | 过渡期会同时存在 Go 和 Rust。完成验收后再从 S1 运行镜像移除多余进程 |
| D06 系统和服务分别发布 | 日常更新减少刷写范围，保留救援路径 | 可执行服务槽位、可用空间及信任根需先验证 |

## 板端交接顺序

1. **代理期**。S49 持有按键、混音器、音量数据报、保存计时器和接收器同步。Rust 仅调用它。现有网页直连 Go，禁止形成 Go → Rust → Go 的请求循环。
2. **离线对照**。给 Go 和 Rust 喂相同的脱敏输入，比较状态、预期硬件值和通知。Rust 的模拟板只记录预期效果，禁止打开真机控制设备。
3. **候选镜像**。S40、S48 和普通固件的 Go 写入路径共用 `/run/cmcc-s1-mixer.lock`。Rust 取得锁后才能创建私有混音器 socket。Go 继续拥有媒体数据报，避免两个进程操作同一地址。实机验证前维持这一分工。
4. **验证与恢复**。检查启动音量、静音、实际写入次数和 S96 同步。进程离线时拒绝新写入，恢复 Rust 后重读状态。要恢复旧版写入者，需按板级恢复方案恢复配套系统，不能只删标记或改权限。
5. **退出过渡期**。逐步迁移接收器、按键业务、设置与联网职责，核对 S99 健康检查、附属命令、灯环及恢复工具。完成同机资源与回退验证后再决定何时移除 Go 常驻程序。

# cmcc-sserverd · CMCC-S1 开发版

`dev-rust` 先在 [CMCC-S1](../../boards/cmcc-s1/README.md) 上验证一套可供不同前端使用的本地 API。默认代理模式使用一个线程，`--s1-mixer` 增加一个混音器工作线程。空闲时等待本机连接。默认版本不编译 MCP，不监听 TCP，也不包含网页资源。

目前音量、媒体静音和麦克风请求通过 `/run/cmcc-media-volume.sock` 交给 [cmcc-web](../../app/webui/speaker_audio.go)。这样实体键、接收器和 API 共用同一份状态和保存逻辑。普通固件仍由 Go 写入 ALSA。独立 [Speaker OS 镜像](../../boards/cmcc-s1/speaker-os/README.md)由 S48 启动 `--s1-mixer`，Go 根据 `/etc/cmcc-s1-rust-mixer` 将当前状态和操作交给 [Rust 混音器](src/audio/mixer.rs)。Go 仍为运行依赖。

`/run/cmcc-s1-mixer.lock` 保证只有一个运行期写入者。从 `0.1.3` 起，[私有协议](../../docs/s1-rust/interfaces.md#s1-混音器协议)处理启动恢复、媒体控制、麦克风、语音阶段和最近 32 条诊断。旧的 `V` 直写已移除，必须使用配套网关。Go 保持状态锁直到 Rust 返回确认，Rust 不跨请求保存当前音量。收音软件门由 Go 在操作前关闭，只有完成 ALSA 解静音并收到确认后才能打开。Rust 不可用时不允许 Go 接管或自动重试。

### 按键和混音器

从 `0.1.7` 起，ARM64 Linux 的 `--s1-mixer` 工作线程用 `poll` 同时处理混音器连接和 [ADC 输入](src/audio/policy/contacts/linux.rs)。正常待机无需轮询设备目录。断开时清除手势，重新发现后恢复。`features.key_input` 报告当前连接状态。网关仅接收有时效的 [K1 通知](../../docs/s1-rust/interfaces.md#s1-按键通知)，不再并行读取输入。业务分发和设置仍依赖 Go。

从 `0.1.5` 起，媒体控制增加 `esphome` 与 `sendspin` 来源。配套网关检查卫星数据报的 Linux 进程凭据，再将两个入口编码为 7、8。混音器只接受这两个来源的绝对音量和媒体静音。语音状态、按键和麦克风仍走各自的通道。历史 API 只提供控制入口，不记录客户端身份。详见[卫星媒体命令](../../docs/s1-rust/interfaces.md#卫星媒体命令)。

自 `0.1.1` 起，在 ARM64 Linux 上通过[控制接口](src/audio/mixer/alsa.rs)直接打开 `/dev/snd/controlC0`，每次重新查询 `CMCCS1` 声卡和控件编号。媒体使用双声道 `CMCC Media Playback Volume`，范围 0–255。麦克风使用双通道布尔控件 `CMCC Mic Capture Switch`，0 代表关闭。声卡、控件类型、可读写权限、通道数或范围不匹配时拒绝写入。每次需要变更时只写一次，再单独读回两个值，全部相符才回复成功。同值媒体命令不写入。运行时无需派生 `timeout` 或 `amixer`，开机的 S40 仍使用 ALSA 工具配置路由和创建控件。

Go 等待写入结果的期限为 2.5 秒。Rust 在写入前使用非阻塞 `poll` 区分正常的半关闭与请求方已经断开，丢弃过期队列项。这个检查不能撤回已经开始的内核操作。上层收到不确定结果时不自动重放，麦克风保持软件阻断。配置只读检查与故障回放见[候选版验证](../../docs/s1-rust/verification.md#speaker-os-候选版复测)。

HTTP 与 MCP 共用 [Backend 接口](src/audio.rs)。当前由 [GoAudio](src/audio/legacy.rs) 转交命令。进程测试直接读取仓库内的 [OpenAPI 契约](../../docs/s1-rust/openapi.json)，核对真实响应。功能边界、板控交接和测试计划见 [S1 工程手册](../../docs/s1-rust/README.md)。

## 构建和测试

在仓库根目录运行。主机测试需要 Unix 环境、Cargo 和 Rust 1.89 或更高版本。默认和 MCP 两组构建都会运行音量策略与进程测试，不需要连接音箱。

```sh
make BOARD=cmcc-s1 test-sserverd
```

[音量策略](src/audio/policy.rs)在 `--s1-mixer` 工作线程执行。触点过滤与单元测试共用实现，模拟板仅编入测试。测试将所有 101 个百分比的档位、按键目标和混音器值与 [Go 基准](tests/fixtures/s1-volume.csv)对照。需要检查旧实现是否发生变化时，在装有 Python 3 和 Go 的主机运行 `python3 services/cmcc-sserverd/tests/volume_reference.py`。脚本用临时 Go 测试覆盖文件读取原函数的输出，默认只比较。确认要更新基准时再加 `--write` 并审阅差异。

交叉构建需要 `aarch64-unknown-linux-musl` 标准库和 `rust-lld`。使用 rustup 时可按下面的方式准备目标并构建两个版本。构建脚本按顺序查找 `RUSTC` 指定的编译器、本地 `.cache/rust-s1/toolchain/bin/rustc` 和系统 `rustc`。

```sh
rustup target add aarch64-unknown-linux-musl
make BOARD=cmcc-s1 sserverd sserverd-mcp
```

默认输出目录为 `out/cmcc-s1/sserverd/`。`cmcc-sserverd` 和 `cmcc-sserverd-mcp` 均为静态链接的 ARM64 Linux 程序。后者包含前者的 HTTP 功能，按需选择一个即可。其他板型不提供这些构建目标。

## 主机试运行

在仓库根目录执行以下命令。服务要求显式设置 `CMCC_MODEL=CMCC-S1`。运行目录默认是 `/run/cmcc-sserverd`，这里只用短路径的临时目录，权限为 `0700`。

```sh
cd services/cmcc-sserverd
export CMCC_MODEL=CMCC-S1
CMCC_SSERVERD_RUN_DIR="$(mktemp -d /tmp/cmcc-s1.XXXXXX)"
export CMCC_SSERVERD_RUN_DIR
cargo build --locked
target/debug/cmcc-sserverd &
pid=$!
sock="$CMCC_SSERVERD_RUN_DIR/api.sock"
for i in 1 2 3 4 5 6 7 8 9 10; do
  test -S "$sock" && break
  sleep 0.1
done
curl --unix-socket "$sock" http://localhost/api/v1/health
echo
curl -i --unix-socket "$sock" http://localhost/api/v1/audio
echo
kill "$pid"
wait "$pid" || true
test -S "$sock" && unlink "$sock"
rmdir "$CMCC_SSERVERD_RUN_DIR"
```

`health` 只检查 Rust 服务。开发机上没有运行音箱后端时，音频请求返回 `503 audio_unavailable`。可以在启动前设置 `CMCC_S1_AUDIO_SOCKET` 指向测试用的 Unix 数据报套接字。设备上使用现有音量后端时，写入指令会改变实际音量。

## HTTP API v1

HTTP 使用运行目录中的 `api.sock`，每次连接处理一个请求。请求头上限 2 KiB，最多 16 个字段。PUT 需要 `Content-Type: application/json` 和 `Content-Length`，正文上限 128 字节，不支持分块传输。Speaker OS 的[网页入口](../../app/webui/speaker_remote.go)仅代理下表八项，未设置密码时仅允许通过 USB 管理，写操作还校验同源和专用请求头。

| 方法 | 路径 | 用途或请求体 |
| --- | --- | --- |
| GET | `/api/v1/health` | 服务名、版本、型号和 API 版本 |
| GET | `/api/v1/device/capabilities` | S1 的麦克风、灯珠、播放和采集采样率，以及编译时支持的功能 |
| GET | `/api/v1/device/runtime` | 只读系统版本、内存和语音阶段，失败返回 `503 runtime_unavailable` |
| GET | `/api/v1/audio` | 获取音量、媒体静音和麦克风静音状态 |
| GET | `/api/v1/audio/events` | 当前进程内最近 32 条记录，参见[事件格式与访问限制](../../docs/s1-rust/interfaces.md)。未启用混音器或混音器忙时返回 503 |
| PUT | `/api/v1/audio/volume` | `{"percent":25}`，取值为 0 到 100 的整数 |
| PUT | `/api/v1/audio/mute` | `{"muted":true}`，只控制媒体静音 |
| PUT | `/api/v1/audio/microphone` | `{"muted":true}`，只控制麦克风。开麦使用 `false`，MCP 无此写入工具 |

音频状态查询及三条写入接口返回同一种状态。下例表示原音量为 41，媒体已静音，麦克风仍开启。

```json
{"level":0,"percent":41,"step":5,"mediaMuted":true,"micMuted":false}
```

`level` 是当前可听音量，`percent` 是解除静音时恢复的音量，`step` 对应实体键档位。将音量设为 0 会保留之前的非零值。无效参数返回 `400`。后端不可用、响应异常或等待回复超过 3 秒时返回 `503`，此时只读回状态，不自动重发。若 `micPending=true`，语音采集门已关，硬件静音仍待确认。参见[隐私状态与网关策略](../../docs/s1-rust/interfaces.md)。

## 可选 MCP

从 `services/cmcc-sserverd/` 目录启动 stdio 模式。MCP 客户端可按需拉起此进程，退出时关闭标准输入。该模式直接访问同一音量后端，无需另起 HTTP 服务。

```sh
CMCC_MODEL=CMCC-S1 CMCC_SSERVERD_RUN_DIR="$(mktemp -d /tmp/cmcc-mcp.XXXXXX)" \
  cargo run --locked --features mcp -- --mcp-stdio
```

实现的协议版本为 `2025-11-25`。完成 `initialize` 和 `notifications/initialized` 后，可通过 `tools/list` 和 `tools/call` 使用 `speaker_get_audio` 和 `speaker_set_volume`。后者接受 `{"percent":25}`。每行一条 JSON-RPC 消息，含换行最多 8192 字节。

## ARM64 模拟联调

准备 Go、Python 3、`qemu-system-aarch64` 以及能引导 QEMU `virt` 的 ARM64 Linux `Image`。内核需内建 PL011 串口控制台、gzip initramfs、procfs 和 Unix 套接字支持。从仓库根目录运行，替换内核路径即可。

```sh
make BOARD=cmcc-s1 test-sserverd-qemu QEMU_KERNEL=/path/to/virt/Image
```

测试在 Cortex-A53、256 MiB RAM 的无网络虚拟机中启动真实的 `cmcc-web` 和 Rust 程序。`amixer` 只模拟成功返回。测试覆盖音量、静音恢复、非法请求、MCP 与 HTTP 共享状态，以及停止 Go 后端后的 `503`。成功标记为 `CMCC_S1_ARM64_RUST_OK`，完整日志位于 `out/cmcc-s1/sserverd/qemu/output.log`。

`S1-RUST` 行记录默认版进程启动和处理请求后的内存与线程数。内核提供 `smaps_rollup` 时也记录 PSS。数据只覆盖虚拟机中的 Rust 进程。实机还需要验证声卡、按键、灯环、语音唤醒，以及整个系统的可用内存和存储占用。

## 后续迁移范围

- 继续迁移按键业务分发、接收器同步、设置和诊断报告生成，保留实机对照测试。
- Vue 遥控器和语音页使用 v1。自 `0.1.2` 起，[运行快照](src/runtime.rs)按请求读取系统信息与已核实的进程，无常驻采样线程。设备设置和事件推送待迁移。
- 系统镜像继续通过 S1 Recovery 更新。独立服务包的签名校验、受控安装、原子切换和失败回滚仍待开发，保留 `data` 分区的 `noexec` 限制。

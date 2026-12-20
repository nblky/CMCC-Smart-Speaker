# 分区、日志与故障诊断

遇到问题先保留现场，不要先恢复出厂或反复断电。记录型号、系统版本、内核、升级包 SHA-256、发生时间和复现操作。以下是本项目固件的行为，原厂系统和旧版 Recovery 不一定有这些工具。

## 能进入系统

1. 连接 USB 数据线。S1、MINI S1I 打开 [192.168.78.1](http://192.168.78.1/#debug)，SL1 打开 [192.168.77.1](http://192.168.77.1/#debug)。按当前管理员策略登录，在调试页点「下载诊断报告」。从 2026.12.2-dev 开始，也可以在可信局域网内访问音箱的 Wi-Fi 地址。请在「安全」中设置 Web 密码并登录，随后可保存和下载诊断。无线免登录会话不能保存或下载完整报告。若设置了仅 USB 访问 Web，仍需先通过 USB 管理。
2. 故障需要重启才能恢复时，先点「保存现场」，重启后再下载。文件包含当前状态、上次手动现场和最近一次自动启动故障（如有）。同类快照只保留一份。普通下载不写 NAND。
3. Web 进程未运行时，使用已配置好的 SSH 公钥或可用的串口终端。`cmcc-diagnostics save` 手动保存，`cmcc-diagnostics export` 输出报告。在已启用 SSH 的电脑上执行下列命令，输出文件保存在电脑端：

```sh
ssh root@192.168.78.1 cmcc-diagnostics export > cmcc-diagnostics.txt
```

报告含机型、版本、时间、运行时长、分区、内存、负载、声卡、内核消息和服务错误计数。S1 另读取复位原因和可用的 pstore。未校时时 UTC 可能不准。服务日志只统计末尾 64 KiB 中的错误关键词，不收集原文、录音、配置或密钥；内核日志会过滤常见凭据和地址，**公开分享前仍需人工复核**。若某服务异常，先在本机检查其 RAM 日志，不要上传整个设置目录。

## S1 音量与语音事件

从 `s1rust.8` 起，在遥控器或语音页点**查看记录**，可以看到最近一次调档的来源、按键时长、前后音量与写入结果。当前页面按浏览器时区展示，点**更新记录**获取新快照。免登录配置需通过 USB 连接。设备时钟尚未同步时先看事件顺序。重启 Rust 或系统都会清空记录。

需要留存时，尽快通过网页**下载诊断报告**。从 `s1rust.7` 起由 [Rust 混音器](../services/cmcc-sserverd/src/audio/policy/history.rs)在 RAM 保留最近 32 条记录，[Go 网关](../app/webui/s1_audio_trace.go)读取并格式化。普通开发版的历史仍由 Go 保管。重启持有历史的进程或断电会清空记录。单独运行 `cmcc-diagnostics export` 或点击「保存现场」无法取得实时记录。旧固件可能没有此段。

在开发机的项目根目录运行[离线提取工具](../boards/cmcc-s1/speaker-os/test/audio_events.py)。它只输出允许的时间、来源、语音阶段、按键时长、音量、播放命令、接收器类型和结果。报告其他内容保留在本机。

```sh
python3 boards/cmcc-s1/speaker-os/test/audio_events.py /path/to/cmcc-diagnostics.txt
```

`key-115` 是音量加，`key-114` 是音量减。`heldMs` 表示被接收的接触时长。按键记录也可能来自 ADC 干扰。`sserverd` 表示经 Rust 接口提交。从 `s1rust.9` 起，`esphome` 和 `sendspin` 分别表示 C++ 卫星收到这两个协议的媒体命令，`tr-volume` 为本地音量工具。网关会核实卫星进程，无法从记录辨认具体 HA 用户。第八版及之前的卫星可能共用 `tr-volume` 入口。

`voice` 阶段只提供时间线。同值绝对命令会被去重，边界处的有效按键仍记录。`result=failed` 表示 Rust 未确认该次媒体写入，前后值是原提交值。若写入后才发生读回错误，需另查实际控件。`unavailable` 表示未取得历史。未完成的手势、进程离线时的请求和部分语音阶段可能缺失。判断原因需要同时对照输入、HA 和播放端记录。

### S1 投播排查

从 `s1rust.21` 起，`local-voice` 表示本地口令调档。从 [`s1rust.22`](s1-rust/voice-22.md) 起，实时报告在混音器历史后追加 Go 网关最近 32 条播放与口令回退记录。两组分别按写入顺序输出，需对照 UTC 时间。音量事件 API 仍只读第一组。

- `transport=local-voice result=unmatched` 表示未匹配完整口令，`timeout` 表示识别等待超时。之后可检查 HA 是否接到语音请求。
- `boundary` 表示已检测到候选，但与整句的起点、终点或时长不符。`multiple` 表示一轮有多个候选。这两种情况都没有下发本地控制。
- 从 `s1rust.27` 起，播放中再次要求继续会记录 `already-playing`，已暂停时再次要求暂停会记录 `already-paused`。两者都不重复发送命令。之前这两种情况会和缺少可用音源一样记录为 `no-source`。
- `transport=key-164 source=dlna command=P result=sent` 表示按键请求暂停 DLNA，调用已返回成功。还需对照接收器的播放状态。其他入口包括 `web`、`esphome`、`local-voice`。P、R、S、A、N、M 分别表示暂停、继续、停止、上一首、下一首、恢复音乐。
- `[Wi-Fi, current dmesg tail]` 只统计本次内核日志末尾可见的 H2C 等待恢复、发送失败和主动断开相关字样。音频服务的 `*_lines` 按含特定关键词的错误或警告行统计，一行可以命中多类。核对实际采集故障时同时看 `/api/voice` 的 `wakeMeter.capture.xruns`、丢帧和处理错误计数。

## S1 蓝牙断续播放

从 [s1rust.26](s1-rust/voice-26.md) 起，对照同一开机期间、同一连接播放前后的两份实时报告。先记下手机当前协商的编码、采样率和卡顿时间。切歌、暂停、重新连接也可能改变计数。

| 计数 | 含义 |
| --- | --- |
| `missing_rtp_packets_lines`、`bt_poll_and_read_error_lines` | RTP 序号不连续或蓝牙读取异常。单凭序号无法定位无线故障 |
| `aac_buffer_fill_error_lines`、`aac_decode_frame_error_lines` | AAC 输入或解码错误 |
| `pcm_fifo_retry_recovered_lines` | 音频管道暂时写满，等待后写完 |
| `pcm_overrun_lines` | 解码输出因管道写满丢弃数据 |
| `bluealsa_source_pcm_read_error_lines` | 播放进程读取管道失败 |
| `alsa_playback_pcm_underrun_lines`、`alsa_playback_pcm_write_error_lines` | 播放缓冲耗尽或写入失败 |

重试恢复和播放缓冲耗尽的警告按工作线程限频，约五秒最多一条。以上统计只包含日志尾部可见的行数，不能换算成卡顿次数或持续时间。零值字段省略。

出现播放欠载时，先对照接收、解码和写满丢帧计数是否同步增加。若只有欠载增加，按重新起播和已持续播放两个阶段分别记录。音频队列偶尔为空时，ALSA 仍可能有余量。对于双声道 16 位 44.1 kHz 音频，管道可读字节数除以 176.4 即队列中已有的音频毫秒数。总容量只能给出上限。

[s1rust.28](s1-rust/voice-28.md) 关闭 Wi-Fi 客户端省电并在蓝牙起播及欠载恢复时预缓冲。可通过 `iw dev wlan0 get power_save` 只读确认。[s1rust.29](s1-rust/voice-29.md) 针对 AAC 44.1 kHz 双声道 16 位增加队列容量和目标时长。现场诊断工具仅在授权的临时测试中运行，不常驻固件。

[s1rust.30](s1-rust/voice-30.md) 对所有 A2DP 接收编码使用相同的缓冲策略。查看 `/run/cmcc-bt/aplay.log` 中的 `S1 playout start` 或 `S1 playout recover`。其中 `rate` 是解码后每秒字节数，`capacity` 是管道实际容量字节数，`gap_ms` 是近期观察到的 PCM 到达间隔峰值。重新打开播放设备时会清空峰值。`target_ms` 是目标储备时长，`waited_ms` 是此次实际等待时间。已有积压或发送停滞都可能让等待提前结束。

## 保存位置

| 机型 | 主要原始分区容量（MiB） | 运行时持久设置源目录 |
| --- | --- | --- |
| S1，256 MiB NAND | `boot` 15，`recovery` 16，`system` 98，`data` 107 | `data` 卷，`/run/cmcc-s1-data/cmcc-settings-v2` |
| SL1，128 MiB NAND | `BOOTIMG1/2` 各 5.75，`ROOTFS1/2` 各 45，`USRDATA` 19.125 | `useradata` 卷（原厂拼写），`/mnt/sl1-userdata/cmcc-settings-v2` |
| MINI S1I，128 MiB SPI NAND | `uboot` 1，`nv` 1，`kernel` 8，`recovery` 16，`system` 74，`userdata` 24 | `user_data` 卷，`/run/cmcc-mini-s1-data/cmcc-settings-v2` |

表中不是完整分区表，也不是实际可用容量。坏块、UBI 和文件系统会占空间。`/proc/mtd` 和 `/sys/class/ubi/` 以实际设备为准。网页升级只更新本板系统和启动镜像或 SL1 的备用槽，独立 Recovery、启动控制和本机数据另有用途；不能把这些区域当日志盘。

启动脚本把上述目录绑定到 `/run/cmcc-config`，成功后创建 `/run/cmcc-settings-ready`。绑定点名称统一，旧目录不搬迁。手动快照 `diagnostic.txt`、自动快照 `boot-fault.txt` 各至多 96 KiB，采用临时文件、同步、原子替换；写入前要求持久化就绪并额外留出约 4 MiB。恢复出厂会清除快照。检查挂载可用：

```sh
cat /proc/mtd
grep ' /run/cmcc-config ' /proc/mounts
df -k /run/cmcc-config
cat /etc/cmcc-release /etc/cmcc-profile
uname -a
sysctl kernel.osrelease kernel.version
```

日常日志保留在 RAM：`/run/cmcc-web.log`、`/run/cmcc-bt/{bluealsa,aplay}.log`、`/run/cmcc-airplay/receiver.log`、`/run/cmcc-dlna/renderer.log`、`/run/cmcc-ha/{voice,pulse}.log`，SL1 另有面板日志。Web 进程每 30 秒检查这些文件，超过 256 KiB 就原地截断；这是软限制，Web 停止或日志突增时可能超出。没有持续把日志写入 NAND。

## 启动失败或重启

- `dev` 在 S99 启动后约 45 秒独立检查一次 Web 进程和严重内核错误。检测到异常并且数据卷可写时保存故障快照。正常启动不覆盖它。`stable` 不自动写，仅保留手动保存、导出和基础内核消息。
- S1 的正常 NAND 启动参数保留 256 KiB `ramoops`（崩溃记录和控制台各 128 KiB）。温重启后可在调试页查看上次内核记录，或检查 `/sys/fs/pstore/`。能否读回取决于引导链是否保留该内存；断电不保留。串口控制台 `ttyAML0`，115200。
- SL1 正式设备树使用 `console=ttynull`，不能假设接串口便能看到内核消息。安装兼容 A/B 引导时，失败试启动可回到已确认槽；先从可工作的槽导出共用数据分区中的快照。早期死机需要另备打开控制台的诊断镜像。
- MINI S1I 配置 `ttyS1` 和 `ttyGS0`，115200 8N1。USB 串口要等控制器初始化后才可用。系统无法引导时参考[只读 RAM 诊断](../boards/mini-s1/README.md#只读-ram-诊断)，不要误用安装镜像。
- SL1、MINI S1I 未提供可靠的上次内核崩溃记录。未进入用户空间、持久卷无法挂载或 45 秒检查前即崩溃的故障，不能依靠自动快照。优先保留引导器、串口或外部采集记录，谨慎评估后再恢复系统。

实现：[诊断与脱敏](../app/webui/diagnostics.go) · [启动检查](../boards/common/rootfs-overlay/etc/init.d/S99cmcc-diagnostics) · [内核配置](../boards/common/kernel-profile.sh)。

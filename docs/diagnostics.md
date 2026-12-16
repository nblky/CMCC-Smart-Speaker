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

# CMCC-S1 过渡与普通升级真机测试

2026 年 12 月 16 日，一台 CMCC-S1 从 `2026-12-15-s1-dlna-ape-v2` 迁移到 `CMCC Speaker OS 2026.12.1-dev`，随后通过新管理页安装了同版本的普通包。两次都从 NAND 正常启动。测试使用 USB 管理网口和 115200 波特率的串口。操作顺序见[过渡指南](transition.md)。

## 安装结果

| 检查点 | 实机结果 |
| --- | --- |
| 升级前 | 核对机型、旧公钥、旧 Recovery、启动镜像和分区布局。备份 `recovery`、`misc` 和 `boot`，主机与设备的 SHA-256 一致。`data` 可用约 84 MiB。 |
| 旧版升级 | 通过旧系统的 Web 接口上传 `cmcc-s1-sysupgrade-v2` 过渡包并确认。串口记录了旧 Recovery 写入 `system`、`boot`，回读校验通过后重启。 |
| 首次启动 | `cmcc-settings-v2` 绑定到 `/run/cmcc-config`，已保存的 Wi-Fi 网络和蓝牙配对均为空。配网热点、BLE 配网启用。旧配置目录保留。 |
| 旧 Recovery 拦截 | 新系统返回 `recoveryRequired=true`、`installReady=false`。暂存接口拒绝安装前的上传，返回 HTTP 409。 |
| 单独更新 Recovery | 在 Mac 上从已校验的 `CMCC-S1-recovery-only.img` 提取 `recovery.img`。通过串口和 USB 在 RAM 启动临时维护环境，核对旧 Recovery、`boot` 和 `misc` 摘要后，只写 `recovery`。完整 16 MiB 分区回读通过。 |
| 重启检查 | 正常系统下 `recovery` 恢复只读，识别 `CMCC-S1-REC-v3`，`installReady=true`。`boot`、`misc` 内容与更新 Recovery 前一致。 |
| 拒绝错误包 | 发送仅含包头和清单的测试样本。旧签名封装、SL1 清单、篡改版本后摘要不匹配，均得到对应错误和 HTTP 400。未确认任何错误样本。 |
| 新版普通升级 | Chromium 打开设备管理页，上传 `cmcc-s1-sysupgrade-v3` 普通包，校验返回 HTTP 200。核对型号、清单 ID、镜像摘要和确认提示，安装返回 HTTP 202。串口确认启动 `CMCC-S1-REC-v3` 并完成第二次写入、回读和重启。 |
| 新配置保留 | 灯环亮度从 100% 改为 87%，普通升级后仍为 87%，测试结束恢复到 100%。暂存目录仅剩 `installed`，`misc` 全分区摘要与迁移前一致。 |

过渡包和普通包内的系统与启动镜像相同。两次安装的依据是独立的确认 ID、各自的 Recovery 启动记录及两组 `Updating system rootfs`、`Updating boot image`、`CMCC-S1 installation verified. Rebooting.` 串口记录。相同的系统版本号无法单独证明第二次写入。

## 服务与待复查项

- 最终运行 Linux `7.3.8`，开发配置。USB 诊断下载成功，报告包含内核消息、分区和 pstore。启动检查未生成故障快照。`data` 迁移前后均有 2 个坏块，UBI 报告损坏块为 0。
- 首次进入新系统时串口出现一次 `AirPlay receiver failed to start`，随后进程自行恢复，后续两次正常启动未复现。最终 `nqptp` 和 `shairport-sync` 均在运行，D-Bus 服务可用，USB 上 RTSP `OPTIONS` 返回 200。首次失败的原因仍待定位。接收器日志另有音频线程实时调度警告。
- DLNA 的 SSDP 发现和设备描述请求均返回 200，名称符合默认规则。蓝牙已启用，别名和扬声器设备类别正确。语音助手进程已运行，麦克风状态为 `capturing`。PulseAudio 日志有首次查找 cookie 文件失败的警告。
- 覆盖范围限于这台 S1 和本批开发版。未验证 Windows USB Burning Tool、断电恢复、手机实际播放、蓝牙音量同步或 Home Assistant 端到端语音。原始串口记录、设备备份和诊断报告留在本机。

## 本批产物 SHA-256

```text
208c171522bdab4915343a470b70ae04d02a3a51d5d39f0ac4415fecbdf6c2ed  cmcc-s1-from-legacy.tar.gz
98b018243242b30eb28c77c4c815816f20dcab2b0444f37cdada5346bbc2b9e3  CMCC-S1-recovery-only.img
769cee190de0c90c4e8e69467c1a54fc0dd7c14cc1ace2ddb7b752773f9908d0  recovery.img
88855b3d91160fa12c1b6cc797b3ca2b8aa632194689a277ca8ad283ca5abcd7  CMCC-S1-web-upgrade.tar.gz
```

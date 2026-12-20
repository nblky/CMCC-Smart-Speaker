# CMCC-S1 · Rust 重构工程手册

`dev-rust` · 设计基线 0.3 · 适用 `BOARD=cmcc-s1` · 对照固件 `2026.12.2-dev`

[CMCC Speaker OS · S1 开发镜像](../../boards/cmcc-s1/speaker-os/README.md)已通过网页在 S1 上从 [`.28`](voice-28.md) 直接升至 [`2026.12.2-dev-s1rust.30`](voice-30.md)。[首次实机记录](trial-20261220.md)覆盖静音 RAM 启动、板级枚举、USB 接口、资源测量和返回原 NAND 系统。

[第三十一版候选包](voice-31.md)默认支持原装与改装两种无线模块，A2DP 只启用 SBC、AAC。双模块版仍待实机验证。

[PR #1 声学移植评估](pr1-acoustics.md)记录四麦校准、定位、灯环、房间 EQ 和 AEC 的离线对照结果及移植建议。

[第三十二版候选包](voice-32.md)已移植四麦健康检查、堵孔向导、定位置信度、播放中备用定位、四灯以内的定向渐隐和回声参考预对齐。自动 EQ 未启用。已验证 .30 Recovery 模拟升级，未实机刷写。

| 要解决的问题 | 交付物 | 使用方式 |
| --- | --- | --- |
| 哪些能力必须保留 | [需求、范围和迁移清单](requirements.md) | 用需求编号核对任务和验收结果 |
| Rust、ESPHome、HA、RK3588S 各做什么 | [架构与技术决策](architecture.md) | 先看当前部署，再看目标图和交接步骤 |
| 用户的一次操作如何完成 | [业务流程与状态机](flows.md) | 用主流程、异常分支和回放样例写测试 |
| 前端和其他进程怎么对接 | [接口与数据设计](interfaces.md) · [OpenAPI](openapi.json) | OpenAPI 只列当前已实现的本机 HTTP 路由。其余接口在设计表中单独标注 |
| 如何独立更新服务和系统 | [升级、数据保护与恢复](updates.md) | 明确安装范围、兼容检查和每个失败点的恢复动作 |
| 按什么顺序实施 | [工作分解、资源预算和验收](verification.md) | 每次交接前记录验证范围、数据和回退方法 |

## 当前可以做什么

- **普通固件**使用 `cmcc-web` 和 `linux-voice-assistant-cpp`。Go 开发树保留了音量诊断，供 Rust 对照。设备是否具备该诊断取决于实际安装版本。
- **开发机**可以启动独立 Rust 进程，走私有 Unix socket 测试 8 个 HTTP 操作。可选 MCP 提供 2 个工具。构建步骤见[服务说明](../../services/cmcc-sserverd/README.md)。
- **Speaker OS 镜像**由 Rust 读取 ADC 按键、计算音量、写入并读回主音量和麦克风，保留最近 32 条媒体和语音阶段事件。Go 提交状态、保存设置并承担按键业务分发、接收器与网页。Go 管理页显示实际唤醒引擎与唤醒词。C++ 用正式版 ESPHome 2026.12.1 消息和单实例 sherpa 唤醒。S1 使用按三个唤醒模型图裁剪的 ONNX Runtime。卫星只使用 HA 的 STT 和 TTS，主路确认帧和命中可在[试机时观察](../../boards/cmcc-s1/speaker-os/README.md#观察四麦和单路唤醒)。媒体记录可区分 ESPHome、Sendspin 与本地音量工具。详见[验证记录](verification.md)。
- **语音与唤醒** [第十九版](voice-19.md)支持自定义双唤醒词、三轮扫频、四孔方位校准和定向灯效。
- **本地口令与投播** [第二十一版](voice-21.md)支持唤醒后本地播放控制和调档。[第二十二版](voice-22.md)增加短口令、ESPHome 外部接收器控制和播放诊断，调整 DLNA 输出。[第二十三版](voice-23.md)降低 DLNA 首次投播等待。[第二十四版](voice-24.md)支持 AAC、aptX 和 aptX HD 接收，并在提示音开始时同步识别本地口令。[第二十五版](voice-25.md)支持离线开关蓝牙。[第二十六版](voice-26.md)实机已协商 AAC 44.1 kHz，新增播放诊断。[第二十七版](voice-27.md)处理提示音期间的口令误拒，区分重复播放操作与缺少音源。
- **蓝牙缓冲** [第二十八版](voice-28.md)按欠载调整预缓冲并关闭 Wi-Fi 省电。[第二十九版](voice-29.md)为 AAC 44.1 kHz 双声道增加起播余量，附现场队列测量和短时断流回归结果。[第三十版](voice-30.md)将同一策略用于 SBC、AAC、aptX 和 aptX HD，按解码后字节率配置队列，并用实际到达间隔调整欠载恢复目标。
- **网页管理** `s1rust.18` 恢复原 Go 管理页，保留[第十七版](web-17.md)的登录策略。Wi-Fi 默认免密，可选 PIN。USB 直连始终免 PIN。
- **下一阶段**验证实体按键操作、四麦拾音、播放回采和全负载内存，再迁移 Go 保留的业务。[独立服务包](updates.md#独立服务包实验)已用虚拟机验证签名、切换与失败恢复。[启动选择器](updates.md#第十五版服务更新)已接入镜像，默认不配置公钥。家庭中心声纹仍在设计中。

## 开发入口

```sh
# 仓库根目录。在开发机执行，无需连接音箱或 HA
make BOARD=cmcc-s1 test-sserverd
python3 services/cmcc-sserverd/tests/volume_reference.py
(cd app/webui && go test -race ./...)
# 已准备好交叉工具链和 ARM64 virt 内核时
make BOARD=cmcc-s1 test-sserverd-qemu QEMU_KERNEL=/path/to/virt/Image
```

首个硬件迁移单元为主音量、媒体静音和实体调档。验证时要能分别回答三个问题。谁发出了命令？谁成功写入了混音器？HA 收到的是状态回报还是新命令？从[异常调档回放](flows.md#异常调档回放)开始。

## 资料维护约定

本目录中“现状”可回溯至源码或测试，“目标”和“建议值”供实施评审。修改已实现的 API 时同步更新 OpenAPI、示例和进程测试。涉及板端写入、身份、升级或资源开销的改动，在合并说明中填入对应需求编号、测量环境、回退入口和未测项。私有 IP、设备日志和音频不进测试夹具。

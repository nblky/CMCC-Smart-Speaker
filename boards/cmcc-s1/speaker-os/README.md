# CMCC Speaker OS · S1 开发镜像

[项目首页](../../../README.md) · [工程手册](../../../docs/s1-rust/README.md) · [板级安装与救援](../README.md) · [语音回放](../../../services/cmcc-kws/README.md)

`BOARD=cmcc-s1` 专用。[第十九版语音设置和真机检查](../../../docs/s1-rust/voice-19.md)。`2026.12.2-dev-s1rust.18` 恢复 Go 内嵌管理页，保留[第十七版](../../../docs/s1-rust/web-17.md)的登录策略。离线验收以 `ACCEPTANCE.md` 所列版本及摘要为准。[实机静音试验](../../../docs/s1-rust/trial-20261220.md)已验证 RAM 启动、设备枚举和返回原系统。实体按键操作、拾音与播放、无线连接及升级回退仍待验收。其他机型和普通 `firmware`、`release` 继续走原有路径。

## 构建与复核

在仓库根目录执行。需要可运行 Linux ARM64 容器的 Docker、GNU Make、Go、Python 3、`dtc`、`fdtget`、`fdtput`、`shasum`，以及 [Rust 1.89+ 的 ARM64 musl 交叉工具链](../../../services/cmcc-sserverd/README.md)。首次构建会联网下载源码、编译依赖和模型。[内核锁文件](kernel.lock)与[语音锁文件](sources.lock)固定版本、网址和 SHA-256。无需导入 S1 原厂 ARM32 唤醒库。

```sh
rustup target add aarch64-unknown-linux-musl
make BOARD=cmcc-s1 speaker-os-upgrade
make BOARD=cmcc-s1 verify-speaker-os-upgrade
(cd out/cmcc-s1/speaker-os-radio/images && shasum -a 256 -c SHA256SUMS)
```

- `speaker-os-kernel` 构建板载内核和设备树。`speaker-os` 同时构建根文件系统、RAM 和 NAND 镜像。`speaker-os-upgrade` 在此基础上打包 v3。
- `speaker-os-ui` 用 Node.js 与 npm 构建实验服务包和离线预览所需的 Vue 文件。默认系统构建不依赖此目标。`speaker-os-kws` 仅生成 ARM64 唤醒程序、共享库和 ORT 模型。`sserverd` 生成独立 Rust 程序。
- [双模块版](../../../docs/s1-rust/voice-31.md)默认工作卷为 `cmcc-speaker-os-s1-radio`，与旧 S1 的卷隔离。`SOS_VOLUME` 可指定全新卷。不要与其他板型或旧固件复用同一个目标树。`JOBS` 控制编译并行度。
- 输出在 `out/cmcc-s1/speaker-os-radio/`。原装单模块可用 `S1_RADIO=stock` 构建，输出在 `out/cmcc-s1/speaker-os/`，使用原来的 `cmcc-speaker-os-s1` 卷。`report.json` 记录普通镜像的准确大小、上限和摘要，升级包另有 `upgrade/SHA256SUMS`。

| 输出 | 用途 | 第十八版（试机镜像为历史值） | 约束 |
| --- | --- | ---: | --- |
| `trial/images/boot-ram.img` | 首次试机专用，关闭 S1 NAND 驱动和 UBI | 34.14 MiB | 48 MiB 加载窗口 |
| `images/boot-ram.img` | 普通 RAM 启动，仍可访问 NAND 与挂载用户设置 | 34.27 MiB | 48 MiB 加载窗口 |
| `images/boot.img` | 普通 NAND 启动镜像 | 4.04 MiB | 15 MiB 分区 |
| `images/system.ubi` | 完整 UBI 镜像 | 60.25 MiB | 98 MiB 分区 |
| `rootfs/rootfs.ubifs` | 升级用文件系统 | 58.12 MiB | 最大 740 个 124 KiB 逻辑擦除块 |
| `upgrade/CMCC-S1-speaker-os-web-upgrade.tar.gz` | 已安装兼容 Recovery v3 的 S1 网页升级 | 53.13 MiB | 暂存时另留 4 MiB，按本机实际可用量检查 |

对比 `2026.12.2-dev` 和 `2026.12.2-dev-s1rust.16` 两份网页包清单，启动镜像从 4,556,800 B 缩至 4,233,216 B，减少 316 KiB。UBIFS 从 72,376,320 B 缩至 61,075,456 B，减少 11,036 KiB。系统分区和用户数据分区仍各自独立。下面提到的 80 MiB 是裁剪前的 Speaker OS 开发镜像大小。

网页包包含 `manifest.json`、校验值、`system.ubifs` 和配套的 `boot.img`。系统载荷写入 `system` 与 `boot`。升级过程还要在 `data` 暂存包和状态，并在 `misc` 设置与清除 Recovery 请求。`upgrade/` 中单独生成的 Recovery、设备树与普通 `images/` 的用途不同，请勿混用。包内摘要只能验证完整性。首次安装、跨旧签名系统迁移以及 Recovery 修复见[板级指南](../README.md)。`data` 继续以 `noexec` 挂载。[独立服务包实验](../../../docs/s1-rust/updates.md#独立服务包实验)通过 `make BOARD=cmcc-s1 test-speaker-os-services` 复测，主机签名工具和测试公钥只加入测试流程。第十五版的网关包含[独立服务选择器](../../../docs/s1-rust/updates.md#第十五版服务更新)，默认镜像没有信任密钥，只用内置版本。追加 `SERVICE_COLD=1` 可复测[五轮冷启动](test/service_cold.py)。测试只在临时目录创建模拟磁盘，不接收物理块设备路径。

## 首次试机镜像

完成 `speaker-os` 或 `speaker-os-upgrade` 后执行下列命令。试机目标复用已构建的根文件系统。更改服务后请先重新构建系统。

```sh
make BOARD=cmcc-s1 speaker-os-trial
make BOARD=cmcc-s1 test-speaker-os-trial
(cd out/cmcc-s1/speaker-os-radio/trial/images && shasum -a 256 -c SHA256SUMS)
```

仅 `trial/images/boot-ram.img` 使用 `7.3.10-cmcc-s1-trial`。试机内核关闭 Meson NAND 驱动、UBI 和 UBIFS。双模块版仅加载本次试机内核签名的模块，原装单模块版禁用模块。离线检查试机模块需要支持 CMS 的 OpenSSL。[S47](S47cmcc-trial) 只追加到试机 RAM 文件系统，初始禁用媒体、麦克风与操作、开机、唤醒提示音，设置保存在 `/run`，Web 只允许 USB。需要核验唤醒时再明确打开麦克风。

`test-speaker-os-trial` 校验板载内核配置、引导地址、镜像载荷与大小。QEMU 使用 `-virt` 内核启动相同的试机根文件系统，用来宾回环地址模拟 USB 管理端点，验证默认静音、控制、语音服务与异常重启。它不能确认 A113X 的引导与硬件行为。

本镜像供临时内存加载。不要把它写入 `boot` 或上传到网页升级入口。加载前需确认 S1 自己的调试串口与 USB 引导连接，不能操作其他主机的串口。试机内核不读取 NAND 里的无线身份，保留[本机临时无线身份参数](../dvfs/ram-radio.c)的支持。通用镜像不包含 MAC 地址。无线身份未核实前不要将它作为原卫星配对使用。

### 试机前的主机检查

[试机工具](ram_boot.py) 的 `check` 离线校验摘要、内核版本横幅、最终配置、设备树和试机启动脚本。`locate` 还会读取 USB 描述符，显示连接的 S1 管理口所在的总线和物理端口。`locate` 需要主机上的 PyUSB 和 libusb，实际加载另需带 `AmlogicSoC` 的 `pyamlboot`。主机构建和隔离测试均不会自动加载镜像到设备。

```sh
d=out/cmcc-s1/speaker-os-radio
python3 boards/cmcc-s1/speaker-os/ram_boot.py "$d" check
python3 -m venv "$d/usb-env"
"$d/usb-env/bin/python" -m pip install -r boards/cmcc-s1/speaker-os/requirements-usb.txt
"$d/usb-env/bin/python" boards/cmcc-s1/speaker-os/test/transport.py "$d"
"$d/usb-env/bin/python" boards/cmcc-s1/speaker-os/ram_boot.py "$d" locate
make BOARD=cmcc-s1 speaker-os-usb-check
```

[传输回归](test/transport.py)使用发布版 PyUSB 1.3.1 和 pyamlboot 1.0.0，将完整试机镜像与设备树交给内存模拟设备，禁止 USB 枚举。`locate` 单独只读定位。实际加载使用同一 Python 环境，选中唯一的同物理端口加载器，复用该设备句柄，不再按 VID/PID 重新搜索。

先确认可中断服务、调试串口接在 S1、USB 线保持原端口。串口由操作者独立控制。`load --usb <本次 locate 输出>` 在 S1 仍运行原系统时启动，等待 90 秒。通过已核实的 S1 控制台正常重启，观察串口和主机加载器。此机 U-Boot 会在 `stop autoboot` 前短暂出现 `InUsbBurn`。如果主机已识别同端口的 AXG U-Boot 并开始传输，保持串口只读，等待启动。仅当加载器仍在等待且出现倒计时，才中断引导并在核实的 `axg_s420_v1#` 环境进入 USB 模式。请勿把 BootROM、其他主机的串口或 USB 网卡当成已就绪的加载器。

工具只接受同一端口上唯一的 AXG U-Boot USB 目标，按块传输并读回 `0x01000000` 的设备树和 `0x06000000` 的试机镜像。两份数据完全一致后只发一次 `bootm 06000000`。没有串口写入、自动重启、刷写命令或 BL301 操作。若启动时 USB 断开，先查串口与重新枚举状态，避免盲目重发。重新出现管理网卡后，先运行 `speaker-os-usb-trial`，再操作按键。本次第十六版实机已验证定位、RAM 读回和启动。

## 适配点

- Linux `7.3.10-cmcc-s1` 与 Buildroot `2026.02.3`。[配置脚本](kernel.sh)在 `olddefconfig` 后检查实际结果。4 核上限、39 位虚拟地址、三级页表、4 KiB 页、`SLUB_TINY`、空闲停 tick、PSCI 空闲和 SCPI 调频。保留 GZIP Recovery、XZ RAM 启动、崩溃日志、温控和看门狗。移除 ARM32 兼容、交换、无关总线设备和部分调试接口。双模块版为 AIC 启用强制签名模块，禁止卸载。
- 第十四版只保留 AXG 系列时钟与引脚控制器。移除未连接的 SPDIF、内置 DAC、PCIe 和 MIPI PHY、虚拟终端、PS/2、eMMC 块设备与多余的块调度器。保留串口、PTY、ADC 按键、GXL USB2 PHY、G12A USB 控制器、SDIO Wi-Fi 的复位与 32 kHz 时钟，以及历史 UBIFS 压缩格式。只有虚拟机启用 `uinput`、模拟声卡和模拟 NAND。构建机验证 GCC 默认启用了 Cortex-A53 835769 勘误修复。
- 同为 Linux 7.3.10，常规版与试机版分别少编入 60 个 `=y` 配置项。板用 `Image.gz` 从第十三版的 4,384,539 B 降到 4,191,374 B，解压后从 10,065,928 B 降至 9,431,048 B。ARM64 头的 `image_size` 从 10,176 KiB 降至 9,536 KiB，包含对齐填充。两版 DTB 字节相同。检查三套最终内核配置可执行 `python3 boards/cmcc-s1/speaker-os/test/check_kernel_profiles.py out/cmcc-s1/speaker-os-radio`，另用临时错误副本验证硬件依赖与试机隔离。
- 复用 [S1 板级补丁和设备树](../linux/)。[打包检查](test/images.py)核验四核、NAND 分区、五键、36 路灯、PDM、TDM 回采、NTP8810、SDIO、蓝牙、USB 和 Android 引导头。`system.ubi` 距分区上限约 37.75 MiB，坏块、UBI 元数据和预留块会影响实机可用量。
- [根文件系统安装](install.sh)移除旧唤醒库、本地 TTS 数据、未使用的编译器运行库与桌面命令行工具，保留 `libmpv` 和 `libsqlite3`。逐字节相同的 SDK 库只存一次。前几版通过去重等措施将 `system.ubi` 从 80.00 MiB 缩至 73.38 MiB。第六版[精简 sherpa 动态库](../../../services/cmcc-kws/README.md#s1-专用的-sherpa-动态库)后，`system.ubi` 缩至 70.88 MiB。第十版改用 Protobuf Lite，移除本地 Whisper 与 SanoTTS，保留 HA 流水线。第十一版 `system.ubi` 为 67.75 MiB。第十二版按[三个模型图裁剪 ONNX Runtime](../../../services/cmcc-kws/README.md#s1-专用的-onnx-runtime)，运行库从 17,963,088 B 缩至 3,983,064 B。`system.ubi` 缩至 60.25 MiB，UBIFS 使用 480 个逻辑擦除块。网页包暂存至少需要 59,856,345 B，含 4 MiB 余量。[构建检查](test/validate.py)核对 439 个 ARM64 ELF，调用目标动态加载器解析其中 436 个有依赖的文件。还会检查语音程序的依赖、体积、HA 后端及停用的命令行参数。按需加载的插件仍需实机测试。

[设备树检查](test/board_contract.py)直接读取编译产物，核对双模块版的 267 个属性及引用。检查范围包括两段内存保留区、四核调频和温控、按键电压和容差、灯环通道顺序、PDM 与 TDM 回采、功放、无线、蓝牙和 USB。试机与常规系统需使用相同的板级连线。[故障测试](test/check_board_faults.py)改动 31 个临时副本，覆盖功放复位、PDM/TDM 引脚和时钟、1.8 V ADC 参考电源、无线供电、USB PHY 和热管理。运行 `python3 boards/cmcc-s1/speaker-os/test/check_board_faults.py out/cmcc-s1/speaker-os-radio/images/linux.dtb --dual-radio` 可单独复测。最终安装树还会核对八个 PDM 槽位与两个回采通道的 ALSA 绑定。上述检查无法验证实体麦克风的相位、灵敏度或实际接线。

## 运行与维护

`S40` 在独占锁内配置声卡并先关闭收音、置零音量。`S48` 启动 `cmcc-sserverd --s1-mixer`，由 Rust 读取 ADC 按键、计算档位、去重，独占主音量和麦克风 ALSA 写入，核对两个声道并保留最近 32 条音量和语音事件。`S49` 的 Go 服务只在确认后提交音量，负责设置持久化、按键业务分发、接收器、网页和诊断格式化。`S96` 运行 PulseAudio 与 C++ 语音服务。卫星使用[带来源的媒体帧](../../../docs/s1-rust/interfaces.md#卫星媒体命令)，网关核实发送进程。ESPHome 和 Sendspin 调音不再启动 `tr-volume` 进程。`/var/lib/pulse` 使用 1 MiB 上限的独立 tmpfs，支持只读根卷并减少 NAND 写入。语音进程只在解除麦克风静音后启动一个 sherpa-onnx 子进程。静音时回收子进程和模型，媒体静音不影响唤醒。详见[控制权交接](../../../docs/s1-rust/architecture.md)。

浏览器访问 `/` 或 `/sl1` 使用 Go 管理页。默认镜像的旧书签 `/remote/` 自动回到首页。语音页显示当前唤醒引擎和唤醒词。安全页提供 Wi-Fi PIN 和 SSH 公钥设置。Rust 接口独立于网页资源，最近 32 条音量和语音阶段记录仍可通过 `GET /api/v1/audio/events` 读取。

从 `s1rust.17` 起，管理页默认免密，Wi-Fi 可选登录 PIN，USB 直连始终免 PIN。原有登录密码继续保护 Wi-Fi。原来只允许 USB 的普通系统升级后会开放局域网管理。请在可信网络中更新，详见[权限矩阵](../../../docs/s1-rust/interfaces.md)。ESPHome 与 Sendspin 分别启用，具体见 [HA 联调](../../../docs/home-assistant.md)。

单独预览实验版 Vue 页面时，开发机先执行 `make BOARD=cmcc-s1 speaker-os-ui`，再运行 `node tools/preview-speaker-ui.mjs`。用浏览器打开 `out/cmcc-s1/speaker-os/preview.html` 可离线操作模拟音量与麦克风。预览内嵌资源和模拟接口，禁止网络请求，不进入镜像。

## 隔离回归

```sh
# 先完成上面的系统构建。QEMU 使用专用的 virt 内核。
make BOARD=cmcc-s1 test-speaker-os-qemu
# 单独启动 Rust，执行 100 轮音量扫描并空闲 600 秒。
make BOARD=cmcc-s1 test-speaker-os-mixer-bench
# 用三个全新的 Go 网关进程依次执行并发读写，虚拟机无网卡。
make BOARD=cmcc-s1 test-speaker-os-web-bench
make BOARD=cmcc-s1 test-speaker-os-recovery
make BOARD=cmcc-s1 test-speaker-os-install
make BOARD=cmcc-s1 test-speaker-os-usb
# 有本机原版 Recovery 和原版网页包时，可额外核验两个方向的兼容性。
make BOARD=cmcc-s1 test-speaker-os-cross \
  PREVIOUS_RECOVERY=out/cmcc-s1/recovery-upgrade \
  PREVIOUS_PACKAGE=out/cmcc-s1/release/2026.12.2-dev/CMCC-S1-web-upgrade.tar.gz
make BOARD=cmcc-s1 test-sserverd-qemu QEMU_KERNEL=out/cmcc-s1/speaker-os-radio/virt/Image
make BOARD=cmcc-s1 test-sserverd
(cd app/webui && go test -race ./...)
# KWS_SAMPLES 下放置 positive.pcm 与 negative.pcm，格式和依赖见语音回放说明。
make BOARD=cmcc-s1 test-speaker-os-voice KWS_SAMPLES=/path/to/samples SOS_PYTHON=/path/to/venv/bin/python
```

[QEMU 脚本](test/verify.py)使用四核 Cortex-A53、256 MiB、无外部网络。RAM 路径加载实际的 `rootfs.cpio.xz`，NAND 路径按 S1 偏移与容量创建 256 MiB 模拟 NAND，写入只读输入 `system.ubi`，挂载只读系统和独立的 `data` 卷。运行正式 S38 检查持久设置和 `noexec`。存在相应 Recovery 时，另写入它的首个 2 KiB 页，用于验证升级状态检测。测试 init 只在 `-virt` 内核执行，额外文件不会进入发布镜像。两条路径的 `virt/ram.log` 与 `virt/nand.log` 均须出现 `CMCC_S1_OS_OK`。下表是第十四版的记录，单位为 KiB。

| 进程或指标 | RAM 路径 PSS / RSS / RssAnon | 模拟 NAND 路径 PSS / RSS / RssAnon |
| --- | ---: | ---: |
| Rust `cmcc-sserverd` | 392 / 396 / 36 | 240 / 244 / 40 |
| Go `cmcc-web` | 14,273 / 14,280 / 4,520 | 9,893 / 9,900 / 4,580 |
| `linux-voice-assistant-cpp` | 16,544 / 18,964 / 4,496 | 11,267 / 12,760 / 4,500 |
| PulseAudio | 2,323 / 3,820 / 468 | 1,655 / 2,636 / 472 |
| `cmcc-kws` | 21,418 / 23,408 / 10,792 | 19,137 / 20,344 / 10,788 |
| `MemAvailable` | 97,196 | 106,528 |

上表取第十四版第二次恢复唤醒后的快照。第十六版的实测数据见输出目录的 `ACCEPTANCE.md`。为了单独比较内核，本次固定第十四版根文件系统，交替引导第十三和第十四版的 `virt` 内核各三次。每次取恢复后第 8–12 秒的五组样本中位数，再取三轮中位数。

| 指标（KiB） | 第十三版内核 | 第十四版内核 |
| --- | ---: | ---: |
| 启动日志中的代码、读写数据、只读数据和 BSS 合计 | 9,607 | 8,963 |
| 启动日志中的 reserved | 48,680 | 48,040 |
| 三轮 `MemAvailable` | 96,972 / 96,072 / 95,624 | 97,208 / 99,752 / 99,812 |
| `MemAvailable` 中位数 | 96,072 | 99,752 |
| 五项服务 PSS 合计中位数 | 55,180 | 55,091 |

内核各段合计减少 644 KiB，三轮一致。`MemAvailable` 的变化包含调度、缓存与启动时序影响，不能全部算作内核精简收益。上述内存指标存在重叠，不能相加。另一组固定第十四版虚拟机内核、仅替换根文件系统的测试在恢复后立即读取，三次启动 `MemAvailable` 中位数分别是 93,072 和 91,856 KiB，采样时刻与上表不同。实机运行内存还需在 A113X 上测量。

第十二版和第十三版各三次启动的单次采样 `MemAvailable` 中位数为 95,808 和 89,172 KiB。另各重复三次，每轮以恢复后第 8–12 秒的五组数据取中位数，再取三轮中位数。第十二版和第十三版分别为 96,636 和 96,964 KiB。五个进程的 PSS 合计分别为 54,916 和 54,796 KiB。早期采样的差距未在后五组读数中持续出现。上述数据均来自模拟环境。

第十一版与第十二版使用同一虚拟机配置，普通 RAM 镜像各启动三次。唤醒进程 PSS 中位数从 40,084 降至 21,487 KiB，减少 18.16 MiB。`RssAnon` 中位数从 19,044 降至 10,800 KiB。整机 `MemAvailable` 中位数从 70,204 增至 91,364 KiB，增加 20.66 MiB。C++ 卫星 PSS 中位数分别为 16,511 与 16,484 KiB。各指标的统计口径不同，不能相加。

另用同一套虚拟机配置交替启动第九版与第十一版，各三次。C++ 语音卫星的 PSS 中位数从 19,040 降至 16,472 KiB，减少 2.51 MiB。唤醒进程的 PSS 中位数分别为 40,079 和 40,076 KiB。整机可用内存中位数分别为 62,836 和 68,892 KiB。文件缓存和启动时序都会影响后者，实机收益仍需在同一台 S1 上复测。

第八版与第九版另一次交替启动对照中，唤醒进程的 `RssAnon` 中位数由 24,412 降至 19,044 KiB，PSS 由 40,252 降至 40,085 KiB。三个图使用私有文件映射后，驻留的文件页仍计入 PSS。

第十四版另在同一来宾内分别记录第一次静音前后的 `MemAvailable`，用于评估释放唤醒模型的效果。首次静音测试故意锁住 ALSA 控件，硬件写入失败时软件仍须停用唤醒。文件缓存和其他进程都会影响读数。

| 启动环境 | 唤醒运行 KiB | 麦克风静音 KiB | 增加 MiB |
| --- | ---: | ---: | ---: |
| 试机 RAM，256 MiB | 90,524 | 104,784 | 13.93 |
| 普通 RAM，256 MiB | 94,772 | 99,428 | 4.55 |
| 模拟 NAND，256 MiB | 112,300 | 121,660 | 9.14 |
| 试机 RAM，224 MiB | 62,636 | 72,024 | 9.17 |

测试在两条路径中均启动实际的 S48、S49、S96、PulseAudio、C++ 与唤醒程序。测试使用 Linux `snd_dummy` 虚拟声卡、实际 softvol 控件和镜像自带的 ALSA 工具。S40 跳过板级路由，PCM 端点、采集时钟和播放输出使用模拟设备。Rust 直接写入控件，[独立程序](test/mixer.c)按旧曲线核对 101 个音量点与两个通道。核对网页读写、同值去重、静音恢复、写入失败、Rust 停止后拒绝写入、子进程回收及单实例重建。语音启动和唤醒子进程重建前后的主音量读回一致。`/api/v1/device/runtime` 的内存与版本和来宾内实际读数一致，能处理静音、异常退出残留的 PID 和实例重建。完整板级启动、无线和接收器尚未测试。模拟 NAND 使用客体内存存储内容，RSS 还会计入共享页，不能把进程 RSS 相加当作整机占用。

试机根文件系统另外在 256 MiB 和 224 MiB 虚拟机中通过[输入回放](test/probe)。[测试键盘](test/keys.c)通过 Linux `uinput` 创建名为 `keys` 的设备，在 S48 启动前就绪。第十六版仅 Rust 读取输入，两个线程分别负责本机 HTTP 和按键与混音器。每次重启先等 API 和混音器的锁都释放，再清理旧套接字。验证语音状态变化、短接触、长按与重复、八条同值指令、八次独立接触、边界处理与诊断事件。断开按键设备时丢弃未完成的接触，拒绝缺键的设备，重新接入完整设备后用麦克风键核对静音、模型退出和重载。另测网关暂停后过期的按键和未经授权的本机发送者。测试键盘和 ALSA 校验工具只存在于虚拟机覆盖层。详见[异常调档回放](../../../docs/s1-rust/flows.md#异常调档回放)。

`test-speaker-os-recovery` 使用独立来宾，从 `upgrade/recovery.img` 提取实际 ramdisk，运行 ARM64 的 `cmcc-upgrade verify`，确认完整网页包通过、尾部截断 1,024 字节的内存副本被拒绝。它不运行安装命令，不写分区，结果见 `virt/recovery.log`。

`test-speaker-os-install` 使用单独的无网卡、无外接磁盘来宾，在验证 [nandsim 分区布局](test/nand-layout)后执行 [Recovery 安装测试](test/install)。它使用实际 ARM64 安装程序，构造测试用数据卷、设置文件与升级请求。先确认错误 ID 不会覆盖原有内容，再在写入系统卷之后模拟 `nandwrite` 不可用。复核请求与暂存包仍然存在，重新挂载 `data` 并恢复工具后重试。成功条件包括两个载荷读回校验、系统卷版本一致、升级请求已清、`misc` 其余测试字段和测试设置保留。

`test-speaker-os-cross` 复用上述验包与安装测试。原版 Recovery 目录应有 `recovery.img` 和配套的 `recovery.cpio.gz`。分别用原版 Recovery 处理新版包、用新版 Recovery 处理原版包，每组都从独立的空白模拟 NAND 开始。结果见 `virt/install*.log`、`virt/recovery*.log`。故障注入只覆盖进程失败，仍需真实电源中断、坏块、引导和原机设置迁移测试。网页升级后设备保留原有独立 Recovery。

## 复测同一套候选镜像

`speaker-os-acceptance` 使用已生成的普通、试机、升级镜像和 virt 内核。它会运行主机、ARM64 容器、浏览器与 QEMU 测试，使用新目录记录每次结果。测试过程中请勿并行构建到相同的输出目录或 Docker 工作卷，防止覆盖正在使用的二进制和共享库。这个目标不会连接音箱。

先按[语音回放说明](../../../services/cmcc-kws/README.md)准备 `samples` 和 `verify-env`。扩展语料依赖本机普通话合成语音。下列示例在 macOS 上运行。其他系统可使用本地 Chromium 和事先准备的音频。`KWS_CORPUS` 与 `KWS_STREAM_MINUTES` 可省略，省略后只做短句和重置回归。若要同时引用现机预检结果，先执行下节中的只读检查并传入 `PREFLIGHT="$d/usb-preflight.json"`。

```sh
d=out/cmcc-s1/speaker-os-radio
make BOARD=cmcc-s1 speaker-os-virt-kernel
"$d/verify-env/bin/python" -m pip install jsonschema openapi-spec-validator
npm install --prefix "$d/ui-check" --no-audit --no-fund playwright-core@1.66.1
NODE_PATH="$PWD/$d/ui-check/node_modules" CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  make BOARD=cmcc-s1 speaker-os-acceptance \
    PREVIOUS_RECOVERY=out/cmcc-s1/recovery-upgrade \
    PREVIOUS_PACKAGE=out/cmcc-s1/release/2026.12.2-dev/CMCC-S1-web-upgrade.tar.gz \
    KWS_SAMPLES="$d/samples" KWS_CORPUS="$d/verify-corpus" KWS_STREAM_MINUTES=120 \
    SOS_PYTHON="$d/verify-env/bin/python"
```

[复测脚本](test/acceptance.py)核对三份镜像清单、升级载荷、内核版本和测试前后的摘要。构建检查逐块比较 `system.ubi` 中的根卷与 `rootfs.ubifs`。来宾在内存采样后输出 22 个程序、共享库、模型、来源及前端文件的摘要。三条启动路径与额外的 224 MiB 试机路径均应一致。后者为板载 16 MiB HW ROM、3 MiB 安全监控区和其他硬件留出额外余量。本轮 224 MiB 来宾的 `MemAvailable` 采样值为 65,292 KiB。

如需在验收时归档两组专项压力测试，先在同一版镜像上运行 `test-speaker-os-mixer-bench` 和 `test-speaker-os-web-bench`，在验收命令中增加 `MIXER_BENCH="$d/virt/mixer-bench.log" WEB_BENCH="$d/virt/web-bench.log"`。脚本重新核对版本、程序摘要和样本并计算分位数。详见[资源对照](../../../docs/s1-rust/verification.md#过渡网关参数对照)。

### ESPHome 与 Sendspin 隔离联调

在已构建试机根文件系统和 `virt/Image` 的主机上，用独立的 Python 3.13 环境运行。测试库只安装在主机，转发程序仅进入 QEMU 的临时覆盖层。

```sh
d=out/cmcc-s1/speaker-os-radio
python3.13 -m venv "$d/peer-env"
"$d/peer-env/bin/python" -m pip install -r boards/cmcc-s1/speaker-os/test/peer-requirements.txt
make BOARD=cmcc-s1 test-speaker-os-peers PEER_PYTHON="$d/peer-env/bin/python"
```

完整验收命令加 `PEER_PYTHON="$d/peer-env/bin/python"` 即可把两组联调加入报告。每组独立启动 224 MiB 来宾，使用 `-nic none`、临时 Unix 套接字和第二路虚拟串口，连接来宾回环地址上的真实卫星。ESPHome 使用主机回环端口。Sendspin 仅使用临时身份，在确认未授权时没有激活角色后批准本轮播放。测试不接触实机、家庭网络或已保存的配对。复核工具不依赖这两个协议库。

[协议检查](test/peer.py)比对三份程序、来宾日志和协议端回报的摘要及版本。[来宾脚本](test/peer-test)核实初始静音、静音恢复、写入失败后的双声道值、解锁后的下一次调音、板端反馈和八条媒体事件。详见[异常调档回放](../../../docs/s1-rust/flows.md#异常调档回放)。

### 归档对照

`KERNEL_PREVIOUS_OS="$d/previous/s1rust.13"` 保持本版根文件系统和 QEMU 测试工具不变，交替启动前后两版的 `virt/Image` 各三轮。要求 Linux 版本一致且内核文件摘要不同。脚本从两套实际打包的板用和试机镜像提取压缩内核及 ARM64 头，按完整编译标识核对来宾，统计启动时内核各段与运行时可用内存。各轮恢复后读取 13 组样本，先取最后五组中位数，再取三轮中位数。下述 `RAM_PREVIOUS_OS` 则保持内核一致，只切换根文件系统。

可选对照使用已归档的不同版本产物。`RAM_PREVIOUS_OS="$d/previous/s1rust.15"` 使用当前 `virt` 内核和测试覆盖层，交替启动两版普通 RAM 镜像各三轮。同时传入 `RAM_STEADY=1` 可各追加三轮，在恢复后采集 13 组读数，核对同一批进程并单独统计后五组。`KWS_PREVIOUS_TREE="$d/previous/s1rust.8/kws"` 采用候选版的三个 ORT 图和运行库比较两个检测器，需要先按[背景与连读复测](../../../services/cmcc-kws/README.md#背景与连读复测)生成扩展语料。这两项可以分别启用。

`KWS_REFERENCE_RUNTIME="$d/previous/s1rust.11/kws/usr/lib/libonnxruntime.so"` 同样需要扩展语料。该对照仅替换 ORT 运行库，逐条比较 2,863 项回放，所有命中、漏检和误触均须一致。

如需逐条比较唤醒结果，在验收命令中加 `KWS_REFERENCE_LIB="$d/previous/s1rust.5/kws/usr/lib/libsherpa-onnx-c-api.so"`，路径指向本机保存的同版本完整库，同时提供 `KWS_CORPUS`。额外的容器只替换该库，以只读方式挂载相同模型、检测器和测试语料。比较两组正例的逐条结果、负例与 20 个起点，任何一处变化都会停止验收。未指定参考库时不执行这一对照。

测试通过后在 `out/cmcc-s1/speaker-os-radio/ACCEPTANCE.md` 查看可读报告。`evidence/<UTC 时间>/` 包含日志、浏览器截图和带 SHA-256 的 `results.json`。报告只对列出的字节和摘要有效，复测失败时保留上一次成功报告。镜像变化后需重新核对。可在上板前执行 `make BOARD=cmcc-s1 verify-speaker-os-evidence`，离线校验上次通过的本地产物、四次启动的文件列表与日志摘要。校验使用构建目录与当时的前端产物，无需 USB、Docker 或重新编译。它用于发现本机产物被覆盖，不提供发布者身份认证。

执行 `make BOARD=cmcc-s1 archive-speaker-os` 可在 `previous/` 下保存已验收的版本。脚本核对开发机上的源码、程序和预览，复制必要文件并独立复核后再发布目录，遇到同名版本会停止。归档不包含开发机编译缓存、测试音频、临时 QEMU 启动包或外部工具链。`source/` 供审阅当时的实现，未收录绝对符号链接和其他板型所需文件。

复核含 `source/`、`cmcc-sserverd`、`preview.html` 和两份摘要清单的完整归档时，显式指定 `--archive`。这样会直接核对该版保存的程序、网页资源、源码清单和预览文件，后续开发构建不会影响结果。

```sh
python3 boards/cmcc-s1/speaker-os/test/check_release.py out/cmcc-s1/speaker-os/previous/s1rust.16 --archive
```

## USB 只读检查

连接 S1 的 USB 管理口后按阶段选用下列命令。以下 Make 目标均先在主机验包，再向固定 USB 地址发送 GET。没有上传、登录、重启和控制动作。开启全局登录保护的设备需要通过已登录网页人工核对。

```sh
make BOARD=cmcc-s1 speaker-os-usb-check
# 可选。将同一检查的脱敏结果保存到开发机供验收报告使用。
d=out/cmcc-s1/speaker-os-radio
python3 boards/cmcc-s1/speaker-os/test/usb.py "$d/upgrade/CMCC-S1-speaker-os-web-upgrade.tar.gz" > "$d/usb-preflight.json"
# 试机内核启动后，操作按键或解除静音之前
make BOARD=cmcc-s1 speaker-os-usb-trial
# 仅在现场手动开麦后读取，媒体保持静音，ESPHome 和 Sendspin 保持关闭
make BOARD=cmcc-s1 speaker-os-usb-check-mic-open
# 媒体仍静音，音箱已手动开麦。只读观察 60 秒
make BOARD=cmcc-s1 speaker-os-usb-watch-mic WATCH_SECONDS=60
# 再次手动静音，待唤醒进程退出后核对
make BOARD=cmcc-s1 speaker-os-usb-check-mic-closed
# 仅在确认 NAND 已升级且启动稳定后执行
make BOARD=cmcc-s1 speaker-os-usb-installed
```

[检查脚本](test/usb.py)比对型号、布局、启动方式、持久设置、现有版本与 Recovery 状态。`minimumStageBytes` 包含 4 MiB 余量。新版 `/api/firmware-status` 在 NAND 启动且数据卷可用时返回 `upgrade.stageFreeBytes`。只读工具输出 `actualStageFreeBytes` 和 `stageSpaceReady`，旧版缺字段时两项均为 `null`，不能据此确认暂存成功。数值是当时可用空间的快照，实际上传会再次校验容量。试机检查要求 RAM 启动、无 NAND 分区、管理页仅 USB 可访问、媒体和麦克风静音、恢复音量 8%、语音阶段为静音并关闭提示音。首次试机检查还会读取当前 Rust 进程的音量记录，发现已覆盖的历史、调档或活跃语音时停止。该记录不包含 S40 初始化和 Rust 启动恢复，也不能证明真实扬声器没有发声。安装后检查还会核对版本、内核、Rust API、音量状态、阵列报告与集成开关。`test-speaker-os-usb` 在无设备条件下验证五种检查模式及试机工具的端口、阶段、读取校验和启动条件。QEMU 还会把来宾中实际服务的响应交给同一套检查函数。真人唤醒和物理按键仍需现场验收。

### 现机硬件基线与坏块模拟

`make -s BOARD=cmcc-s1 speaker-os-usb-board` 通过 USB 读取原有网页的运行状态、遥测和内核日志。旧接口的两项查询使用固定的 JSON POST。结果只包含系统版本、内存、温度、CPU 策略和 UBI 计数，不保存原始日志。日志轮转后缺少启动信息时检查会中止。设备必须处于 NAND 启动状态。

2026 年 12 月 20 日，在当前 S1 的旧版 `2026.12.2-dev` 上读到 9 档 SCPI 频率、1,488 MHz 硬件上限、1,200 MHz 策略上限和 5,000 µs 调频间隔。系统分区 784 个好块，数据分区 854 个好块、2 个坏块。两个分区的 `corrupted PEBs` 均为零。该记录不能给出坏块位置、剩余寿命或可用暂存空间。

完成构建及测试工具准备后，可执行 `python3 boards/cmcc-s1/speaker-os/test/verify.py out/cmcc-s1/speaker-os-radio --mode bad-data`。两个独立 QEMU 来宾在 `nandsim` 的数据分区模拟两个坏块，位置为全盘第 1192 和 1600 号块。一个来宾挂载并启动系统，另一个运行 Recovery、模拟写入失败和重试，核对设置与镜像读回。脚本按 MTD 分区和 UBI 绑定解析，兼容 Recovery 与常规系统相反的挂载顺序。

### 旧系统上的隔离回放

可在不替换旧系统的情况下测量真实 A53 上的推理和内存。先按[唤醒测试说明](../../../services/cmcc-kws/README.md#回放与语音协议测试)准备两段合成语料。两条命令都要在已验收的工作目录运行。常规构建不会连接设备。

```sh
d=out/cmcc-s1/speaker-os-radio
make BOARD=cmcc-s1 test-speaker-os-isolated KWS_SAMPLES="$d/samples"
# 只有下一条会访问已连接的音箱，要求已有 USB SSH 登录权限
make BOARD=cmcc-s1 speaker-os-usb-isolated KWS_SAMPLES="$d/samples"
```

[打包程序](test/isolated.py)比对已验收的 Rust 程序、唤醒进程、模型、词表与共享库。只打包指定文件，原始家庭录音不应放入测试目录。`isolated.tar` 包含测试用 PCM 文件，保存在开发机上，不能作为网页升级包使用。USB 入口不会修改 SSH 或网页认证设置。操作前确认设备空闲，USB 入口会临时占用内存和 CPU。

[运行脚本](test/isolated.sh)只接受 S1 NAND 系统，在 `tmpfs` 上检查至少 40 MiB 临时空间和 80 MiB 可用内存，再接收并核对最多 20 MiB 的包。两个待测程序依次在没有 `/dev`、`/sys` 和 `/proc` 的独立根目录内以非特权账号运行。父进程只读取自己的子进程统计。Rust 仅接受私有 Unix socket 健康查询，不启用混音器。唤醒进程接收合成 PCM，不申请麦克风或访问现有卫星。脚本退出时清理临时目录。

[回放工具](test/isolated.c)每 16 ms 发送 256 个采样点，要求一次负例不触发，随后两次正例各命中一次。`maxAckLagUs` 表示每组 64 帧的确认时间相对该组末帧计划发送时间的最大延迟，包含调度和首次加载，不代表实际唤醒响应时间。`cpuUs` 是唤醒子进程整个生命周期的 CPU 时间。`FIXTURE ONLY` 属于容器，只有独立的 `S1 USB` 结果来自实机。该测试不覆盖完整 S1 音频链路或新内核启动。

### 旧固件的暂存容量检查

旧版 `2026.12.2-dev` 只报告 `installReady` 时，可以从已经授权的 S1 控制台运行[只读空间检查](test/stage-space.sh)，参数是待安装的网页包字节数。若设备已经启用了 USB SSH，可直接在开发机执行以下命令。脚本不安装到音箱，不改动 SSH、挂载、升级状态或设置。

```sh
make BOARD=cmcc-s1 verify-speaker-os-upgrade
pkg=out/cmcc-s1/speaker-os-radio/upgrade/CMCC-S1-speaker-os-web-upgrade.tar.gz
bytes=$(wc -c < "$pkg" | tr -d ' ')
ssh root@192.168.78.1 sh -s -- "$bytes" < boards/cmcc-s1/speaker-os/test/stage-space.sh
```

脚本核对设备树、NAND 根卷、持久设置、`data` 分区位置和大小、UBI 卷及 `rw,noexec` 挂载，再读取 `df -Pk /run/cmcc-s1-data`。退出码 0 表示空间达到包大小加 4 MiB，1 表示不足，2 表示无法确认目标或读数。第十二版网页包要求至少 58,650 KiB 可用。`FIXTURE ONLY` 表示模拟测试。核实空间后仍需检查 Recovery、备份和恢复条件。

### 旧版四麦采集基线

S1 仍运行旧版 NAND 固件时，可以只读记录已运行的采集和唤醒计数。无需启动 SSH、重启、开麦或播放音频。请先确认麦克风已经处于使用状态。

```sh
make -s BOARD=cmcc-s1 speaker-os-usb-baseline-mic WATCH_SECONDS=60
```

[采样工具](test/capture_baseline.py)前后核对 USB、板型、固件、内核及 NAND 启动状态，每秒查询一次 `/api/voice`。旧版的主路和四个方向槽位可同时增长。工具只保留计数差和窗口统计，不保存电平、方向、语音或设备标识。`echoCancellation` 只有在 `echoActive` 和 `referenceActive` 同时成立时为真。没有播放参考信号时，不能根据该字段判断消回声效果。

2026 年 12 月 20 日对原系统 `2026.12.2-dev`、Linux `7.3.8` 的一次 60 秒 USB 采样中，采集增加 6,000 个周期，五路各确认 3,776 帧。没有 XRUN、超时、发送失败或唤醒命中。另一段 120 秒观察中有 12,000 个采集周期，五路各确认 7,488 帧。两个窗口有重叠，不能合并为 180 秒独立样本。均未观测到播放参考信号。新版 S1 是否能在单路处理下达到目标唤醒率和延迟仍需真人复测。

### 观察四麦和单路唤醒

开麦检查要求四个有效电平、采集周期计数和可核实的唤醒进程。输出只保留 `periods`、`xruns`、`overBudget`、`captureGaps`、`droppedFrames`、`processingErrors` 等计数，不保存各路电平、录音或事件时间。再次静音时要求电平、唤醒仪表和唤醒进程内存读数清空。两个命令都要求试机内核、无 NAND、USB 管理、媒体静音、恢复值 8%、无媒体调档记录。可在无外网 QEMU 中运行 `python3 boards/cmcc-s1/speaker-os/test/verify.py out/cmcc-s1/speaker-os-radio --mode trial-mic` 复测这条流程。此处模拟输入为静音，四路数据格式合格仍须逐路核验实体麦克风和回采。

[持续采样工具](test/capture_watch.py)只适用于已手动开麦的试机版，`WATCH_SECONDS` 默认 60，范围 5–3600。首尾核对试机保护条件，每秒读取音频、协议开关、运行状态与语音仪表。工具不切换麦克风，不保存录音、各路电平或身份信息。计数倒退、采集停滞、漏采、发现方向检测器活动或全程没有主路进度时返回失败。实机出现命中时保留计数，需对照现场判断。

- `delta` 是首尾累计计数之差，覆盖采集周期、XRUN、超时、采集间断、短读、中断、主路确认帧、命中与发送失败。采集每 25 个周期上报，检测器每 64 帧确认一次。`longestUnchangedIntervals` 表示主路确认帧连续未变化的最长采样间隔数。
- `sampledWindowMax` 只取采到的短窗口中 `processingErrors`、`droppedFrames` 和 `maxUs` 的最大值。中间未采到的窗口可能含有异常。不能将这些值做首尾差分或视为整个观察期的总数。

离线复测可执行 `python3 boards/cmcc-s1/speaker-os/test/verify.py out/cmcc-s1/speaker-os-radio --mode trial-watch`。224 MiB 来宾用模拟静音输入记录 9 个采样点，要求主路持续处理，期间没有命中。第十二版这轮采集增加 725 个周期，主路确认 448 帧，发送失败、XRUN 和超过 10 ms 的周期均为零。加入两种协议联调后，完整验收共 14 个 QEMU 场景。

### 同机资源对照

[主机采样器](test/measure.py)固定访问 USB 管理地址。它先后两次读取型号、版本、启动模式和运行时间，中间每秒调用一次网页的只读遥测查询 `POST /api/telemetry`，请求体为 `{}`。只保存时间、板型与版本、内存、CPU 计数和最高温度，不读取录音，不在音箱安装程序。HTTP 查询本身有少量开销。请在原版和候选版保持同样的联网、音量、播放和麦克风状态。设备重启、响应失败、计数倒退或采样超时会终止本轮，不覆盖已有文件。

```sh
python3 boards/cmcc-s1/speaker-os/test/measure.py out/cmcc-s1/speaker-os-radio/baseline.json --seconds 600
```

`summary` 记录整机 `MemAvailable` 的最小值、中位数、最大值。`cpuBusyPercent` 取首尾七项 CPU 计数的增量，排除空闲和 I/O 等待，100% 表示全机满载。该接口不提供进程 PSS。试机默认麦克风静音，RAM 根文件系统也占内存，不能直接与 NAND 常规运行比较。

复测命令可加 `BASELINE="$d/baseline.json"`。报告会检查采样板型、原版内核、原版固件和启动方式，重新计算摘要数据。原始序列保存在开发机。`PREFLIGHT` 与 `BASELINE` 都只读取已有文件。

### 串口现场清单

[硬件检查脚本](test/hardware.sh)可在候选版启动稳定后通过 S1 本机控制台执行。试机镜像自带 `/usr/bin/cmcc-s1-check`。在 S1 串口执行 `cmcc-s1-check` 即可，不会开麦、发声或连接外部网络。普通镜像不安装该命令。可从已经授权的控制台把脚本交给 `sh`，或在已配置好 USB SSH 的设备上从开发机运行下列命令。试机版使用临时设置，默认不会继承原版 SSH 配置。

```sh
ssh root@192.168.78.1 sh -s <boards/cmcc-s1/speaker-os/test/hardware.sh
```

脚本只读内核状态、设备节点和进程统计。核对板型和内核后检查四核共享的 SCPI 调频策略、`schedutil`、`aml_thermal` 实际启用状态、70 和 80 °C 两档 CPU 降频绑定、90 °C 临界阈值及 5 °C 回差、36 个灯通道、按键、声卡与回采、两个 softvol 控件的类型和左右声道读回、麦克风软件门与开关的一致性、USB、无线、蓝牙、持久卷和各服务的实例数、PSS、匿名内存、高水位和线程数。麦克风静音时应有四个常驻进程且 `cmcc-kws` 为零，解除静音后应有一个 `cmcc-kws`。试机版发现 NAND、UBI 或已挂载设置时报告异常。退出码 0 表示清单符合预期，1 表示存在 `CHECK` 项，2 表示目标不匹配。测试夹具会输出 `FIXTURE ONLY`，不得作为实机证据。节点出现后仍须验证物理行为。

发生调档异常可立即下载网页的实时诊断报告，按[音量事件提取说明](../../../docs/diagnostics.md#s1-音量与语音事件)在开发机离线分析。

## S1 实机验收顺序

1. 记录旧系统版本、分区、设备树来源、Recovery v3、设置持久性和实际剩余空间。保存设置与可恢复的同机备份。准备 USB 救援路径。首次实机验证优先采用 `trial/images/boot-ram.img`，加载需要中断现有音箱服务。
2. 静音或低音量启动。确认 USB 管理、四核、温度、调频和音频设备枚举。试机版检查 NAND 不可见，常规版检查分区和持久化。逐个检查五键、12 颗灯、四麦和回采通道。确认麦克风关闭时无音频上行，语音结束后不反复调档。
3. 验证 Wi-Fi、蓝牙、AirPlay、DLNA、Sendspin、HA 卫星与原实体映射。用固定距离和音量测试安静、手机外放、音箱播歌、播报中的唤醒及误触发。记录漏检、误触/小时、首帧时延、打断延迟和 XRUN。
4. 与旧版在同机同配置复测待机、播放、对话和同时运行时的可用内存、进程 PSS、高水位、CPU 和写盘。做 24 小时压力测试。测量方法见[验收矩阵](../../../docs/s1-rust/verification.md)。
5. 准备好恢复手段并获得写入授权后，再用 v3 网页包做 NAND 升级、冷启动与恢复测试。网页包不会更新独立 Recovery 与 `_aml_dtb`。S1 没有双系统自动回滚保障。

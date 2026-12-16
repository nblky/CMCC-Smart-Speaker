# CMCC-MINI S1I

CMCC-MINI S1I 主板为 `miniS1-box-v2`，君正 X1830，MIPS32 小端，128 MiB RAM 和 128 MiB SPI-NAND。正式系统使用 Linux 7.3.8 与 Buildroot，提供四麦采集、原厂「小度小度」本地唤醒、单区 RGB 灯环和共用管理页。USB NCM 管理地址为 [192.168.78.1](http://192.168.78.1/)。[返回项目首页](../../README.md)

## 构建普通固件

从仓库根目录执行。使用本机原厂 `system` 解包目录导入唤醒库和模型，脚本按[资源清单](wake/assets.sha256)校验。内核使用 `linux/arm64` 容器，根文件系统使用 `linux/amd64` 容器。

```sh
boards/mini-s1/wake/import.sh /path/to/mini-s1-rootfs
make BOARD=cmcc-mini-s1i JOBS=8 release
make BOARD=cmcc-mini-s1i verify-package
```

普通升级包、首刷工具和新版 Recovery 无需升级密钥。系统使用根目录 `VERSION`，可通过 `FIRMWARE_VERSION` 覆盖。旧签名固件请先按[过渡指南](../../docs/transition.md)操作，旧包标识 `MINI-S1` 只用于过渡。首刷需要独立安装工具与原厂 U-Boot 备份。[macOS 安装](installer/README.md) · [Windows 安装](installer/Windows.md)

## 只读 RAM 诊断

最小诊断镜像内置设备树、BusyBox、DWC2 USB CDC ACM，以及 SPI-NAND 和 UBI 只读诊断所需的驱动。该目标可独立构建。

```sh
make BOARD=cmcc-mini-s1i ram-image
```

构建使用本仓库锁定的 Linux 源码和 Docker 内的 MIPS 小端交叉工具链。输出位于 `out/cmcc-mini-s1i/ram/`。`minis1-ram.uImage` 使用原厂镜像的加载及入口地址 `0x81f00000`，封装 MIPS 自解压内核和追加设备树。`minis1-ram.bin` 是相同的 uImage 载荷。两者均供 RAM 启动测试使用。

## Buildroot 管理系统

```sh
make BOARD=cmcc-mini-s1i buildroot-ram-image
```

MIPS 小端 Buildroot 根文件系统使用 Bootlin musl 工具链和共用的 `cmcc-web`。根文件系统在 `out/cmcc-mini-s1i/rootfs/`，完整 RAM 镜像在 `out/cmcc-mini-s1i/ram-buildroot/`。用同一个 BootROM 加载器加载这里的 `minis1-ram.bin`。启动时建立 CDC NCM 网口与 CDC ACM 串口，USB DHCP 地址为 `192.168.78.2/30`，管理服务监听 `192.168.78.1:80`。

原厂 RTL8723DS 初始化读取的控制器是 MSC1。`rtk_wlan_bt_power_ctrl` 将 PB18 拉低开启 Wi-Fi 与蓝牙的 3.3 V 电源，并在约 200 ms 后拉高 PB29（`rtl_bt_en`）和 PB30（`wifi_reset-rtl`）。Buildroot 镜像通过设备树和主线 `rtw88_8723ds` 接入 Wi-Fi，蓝牙由 UART0 的 H5 驱动控制 PB29。

蓝牙接在 UART0，使用 Realtek H5。原厂从 115200 波特启动，然后切换到 3 Mbps 并启用 RTS/CTS。主线 Ingenic 8250 驱动使用 24 MHz 时钟和 16 倍分频，UART0 的最高速率为 1.5 Mbps。板级 `rtl8723ds_config.bin` 从原厂 UART 配置中只修改偏移 `0x000c` 这一项的速率编码，从 `0x04928001` 改为 `0x04928002`。内核在下载蓝牙固件前同时切换两端速率。固件来自 `tools/sources.lock` 锁定的 RTL8723DS 软件包。

蓝牙实机验证覆盖 H5 握手、固件下载、网页配对、手机 A2DP 播放和音箱按键到手机的音量同步。

2026-12-11 实机冷启动后，Mac 通过 DHCP 从 `192.168.78.1` 获得 `192.168.78.2`。管理页已实测扫描和连接 2.4 GHz WPA2 网络，`wlan0` 取得 IPv4 DHCP 地址，并通过 SLAAC 获得 IPv6 ULA 地址。实机日志位于 `out/cmcc-mini-s1i/ram-buildroot/`。

## 主板识别

照片中 PCB 丝印为 `RNS_MINI S1_X1830_AI-V1.0`，日期为 `2018-09-26`。X1830 位于 U1，U2 是 Paragon `PN26G01AWSIUG`，无线模块是 Fn-Link `6223A-SRD`，原厂系统读到 SDIO ID `024c:d723`。

Linux 7.3.8 的 SPI-NAND 层已有 `PN26G01A` 条目。128 MiB 容量、2 KiB 页、128 B OOB 和 128 KiB 擦除块与原厂读数相符。SFC 驱动参考 Ingenic 社区 Linux 6.1 树，诊断版使用 12 MHz 单线 SPI 和 PIO 轮询。六个原厂分区均由设备树标记为只读，系统启动后可先通过 `/proc/mtd` 及 `/sys/class/mtd` 核对分区，再手动挂接 UBI。 [SFC 参考驱动](https://github.com/Ingenic-community/linux/blob/91fe78280ac7dd0dae0f58cb271e821bd39ba97e/drivers/spi/spi-ingenic-sfc.c)

白色七针连接器通过线束接到独立 Micro-USB 小板的 `CN2`。小板丝印为 `RNS_MINI S1_USB_AI-V1.0`。照片可见 Micro-USB 插座、连接器和固定孔。两端的引脚功能及启动选择信号的走线待测。主板另一面与触摸板粘合。

## 原厂启动与触摸键

以这台 CMCC-MINI S1I 的 `mtdblock0_uboot.img` 为准。SPL 从文件偏移 `0x269c` 调用 NAND 启动代码。板级钩子 `0x0a5c`、`0x25cc` 和 `0x25d4` 直接返回。 `0x2e80` 的镜像选择代码读取 `nv.boot` 和 SoC 重启标记，在 `kernel` 与 `recovery` 间选择。该路径未发现 AW9163、面板 GPIO 或长按检测。

完整 U-Boot 的命令表始于 `0x4a194`，包含 `bootm`、`sfcnand`、`reset`，未注册 `usb`、`fastboot` 或 `dfu`。它的 `Hit any key to stop autoboot` 提示使用 U-Boot 控制台，原厂配置为串口。正常上电存在 SPL 直接启动内核的路径。触摸板是否有独立线路连接到芯片的 `PC01 / BOOT_SEL1`，仍需板级确认。

## 面板适配

原厂面板通过 I²C 地址 `0x2c` 的 AW9163 读取五个电容触摸键。PC27 为 SDA，PC28 为 SCL，PC20 为低有效复位，PB13 为下降沿中断。实测五键均能上报按下和释放。原厂键码 `102` 和 `103` 分别对应麦克风静音和播放／暂停，驱动按通用输入接口上报 `KEY_MICMUTE` 和 `KEY_PLAYPAUSE`。音量减、音量加和电话键保留 `KEY_VOLUMEDOWN`、`KEY_VOLUMEUP` 和 `KEY_PHONE`。`/run/cmcc-web.log` 保留键码记录。按键动作依赖各自的音频和语音服务。

### 原厂灯环控制

`/etc/init.d/S11start_led` 运行 `start_led_demo`。该程序通过 `libhardware.so` 调用 `set_rgb_led_range_bright()`，由库打开 `/dev/x01_led`。原厂的 `S40copy_led_effect` 将 `/data/led_effect` 的文件同步到 `/usr/data/led_effect`。AW9163 也有单独的 LED 寄存器，原厂开机灯走的是 `x01_led`。

| 原厂内核通道标签 | X1830 输出 | GPIO |
| --- | --- | --- |
| red | TCU PWM 0 | PC11 |
| green | TCU PWM 1 | PC12 |
| blue | TCU PWM 2 | PC13 |

原厂 `x01_led` 的板级数据报告类型 1 和三个 PWM 通道。其用户态库按每组三个通道计算范围，`/data/led_effect/led_effect.json` 的 `led_num` 也设为 1。类型 1 分支把内存里的第 2、1、0 字节装入驱动缓冲区，将小端 MIPS 的 `0xRRGGBB` 按红、绿、蓝送给 PWM 0、1、2。

| 原厂场景 | 灯效色值 |
| --- | --- |
| 普通唤醒 | `#0000FF` |
| 唤醒聚焦 | `#00EEEE` |
| 语音解析、播报 | `#3399CC` |
| 静音、禁麦 | `#FF0099` |
| 音量 | `#808080`、`#FFFFFF` |

上述色值来自该机只读挂载的原厂数据卷。自制固件在识别到「小度小度」时整圈显示绿色（RGB 0、200、0）约两秒，再由当前灯效接管。开机阶段的 `start_led_demo` 自带的三个通道值均为 150，这与语音服务读取的灯效表分开。

原厂周期为 30 µs，外部时钟为 24 MHz，完整周期为 720 个计数。驱动先用 `亮度 × 30000 / 255` 把输入换算为纳秒，再设置 `TDHR = TDFR − 有效计数`。板级配置使 `INITL` 为低，计数到比较值后进入有效高电平。`tcu_as_timer_config()` 根据比较值切换引脚复用。零占空比切成 GPIO 低电平，满占空比切成 GPIO 高电平，其余值使用 PWM。`x01_led_ioctl()` 在两个端点均调用 `pwm_disable()`。

共用 Web 的 `/#ring` 按一个 RGB 区域显示，提供调色、亮度、待机灯和启动闪烁。预览读取设备当前的 RGB 帧，与调色器使用同一套通道顺序。实机已验证从纯蓝直接切换为纯绿时，网页和实体颜色一致。混色的实际色相受三路发光强度影响，RGB 驱动值相同的两路可能亮度不同。

## Micro-USB 验证

- 原厂 Linux 3.10.14 使用 ADB，Mac 识别为 `18d1:d002` 和 `Duros_dev`。
- 无按键冷上电及 `adb reboot bootloader` 均回到原厂 ADB。监听未捕获 X1830 BootROM 下载设备。
- X1830 手册第 21.3.3、32.4 和 32.6.3 节说明，复位采样的 `BOOT_SEL[1:0]` 由 PC01、PC00 提供，采样值为 `11` 时进入 USB 下载模式。手册列出的 USB ID 是 `a108:4785`。 [X1830 编程手册](https://github.com/Ingenic-community/datasheets/blob/main/X/X1830_PM_20200316.pdf)
- 2026-12-11 的 Micro-USB ID 与 GND 测试中，CMCC-MINI S1I 在 09:41:50 以 `a108:c309` 枚举。BootROM 的只读 `VR_GET_CPU_INFO` 请求返回八个字节 `54 20 33 20 30 20 56 20`。小板 ID 信号到主板启动选择信号的实际接法待测。
- 原厂 SPL 在文件偏移 `0x0af0` 调用 DDR 初始化，随后在 `0x0ba4` 进入 NAND 启动路径。USB 下载的第一阶段可参考原厂板级参数，初始化 DDR 后将控制权交回 BootROM。先用 USB 检查 DDR 读回，再加载内核到 RAM。启动成功后，Mac 应出现 `/dev/cu.usbmodem*`，可通过 `uname -r` 和 `dmesg` 核对版本和启动日志。

已离线校验 uImage 头及载荷 CRC、追加的 DTB 和内嵌的 initramfs。镜像里的 MIPS BusyBox 已经通过 ADB 在原厂系统的临时目录中执行。2026-12-11 在真机上冷启动到 BootROM，经 DDR 和镜像读回校验后从 RAM 启动。Mac 通过 `/dev/cu.usbmodem21201` 的诊断 shell 确认 `uname -r` 为 `7.3.8`，读取了设备树型号和完整 `dmesg`。本地日志位于 `out/cmcc-mini-s1i/usb-boot/kernel-validation.log`。

## 从 Mac 启动 RAM 镜像

准备 Python 3、Homebrew 的 `llvm` 与 `libusb`，以及本机校验过的原厂 `mtdblock0_uboot.img`。按 ID 接 GND 的接线冷上电，等 Mac 枚举出 `a108:c309`，然后运行：

```sh
python3 boards/mini-s1/usb/ram-boot.py /path/to/mtdblock0_uboot.img out/cmcc-mini-s1i/ram/minis1-ram.bin
```

加载器从原厂备份提取 SPL 的板级 DDR 初始化代码，运行到 NAND 启动前即返回 BootROM。完成两个 DDR 区域及内核载荷的读回后，再启动内核。芯片每次冷启动只执行一次第一阶段程序。

## 原厂机首次安装

首刷包从 Micro‑USB BootROM 加载独立 RAM 安装环境，备份原机分区并回读校验普通固件和配套 Recovery。安装和打包步骤见 [macOS 首刷](installer/README.md)和 [Windows 11 首刷](installer/Windows.md)。旧项目固件过渡另有[仅更新 Recovery 的工具](installer/Recovery.md)。

## 检查原厂 NAND

在 USB 诊断终端运行 `cat /proc/mtd`。原厂布局依次为 `uboot`、`nv`、`kernel`、`recovery`、`system` 和 `userdata`。从 `/sys/class/mtd/mtdN` 读取 `flags`、`bad_blocks` 和 `ecc_failures`。六个分区的 `flags` 应清除 `MTD_WRITEABLE`（`0x400`），此时可以用 `sha256sum /dev/mtd0ro` 与原厂的 U-Boot 备份比对。

确认 `mtd4` 和 `mtd5` 的分区名及只读标记后，再挂接和挂载 UBI：

```sh
ubiattach -m 4 -d 0 /dev/ubi_ctrl
ubiattach -m 5 -d 1 /dev/ubi_ctrl
cat /sys/class/ubi/ubi0/ro_mode /sys/class/ubi/ubi1/ro_mode
mkdir -p /tmp/system /tmp/userdata
mount -t ubifs -o ro ubi0:system /tmp/system
mount -t ubifs -o ro ubi1:user_data /tmp/userdata
```

2026-12-11 实机从 USB BootROM 启动该镜像。六个分区的大小和只读标记均通过检查，`uboot` 和 `nv` 的读回 SHA‑256 均与原厂备份一致。检测到 `kernel` 有一个坏块，`system` 有两个，与原厂记录一致。 `system` 的 581 个 LEB 和 `user_data` 的 168 个 LEB 均通过 UBI 识别并以只读方式挂载。读取过程中有 ECC 可纠正位翻转，六个分区的不可纠正计数均为零。实机日志位于 `out/cmcc-mini-s1i/nand-probe/`。

## NAND 安装与网页升级

```sh
make BOARD=cmcc-mini-s1i nand-images
```

`out/cmcc-mini-s1i/nand-candidate/` 包含 `minis1-nand.uImage`、`system.ubifs` 和 SHA-256 清单。内核以原厂 legacy uImage 格式封装，加载与入口地址均为 `0x81f00000`，附带 CMCC-MINI S1I 设备树。Linux 从 `system` MTD 上的同名 UBI 卷只读挂载 UBIFS。根文件系统采用 2,048 字节最小 I/O 单元和 126,976 字节 LEB。新版挂载 `userdata:user_data` 来保存本机设置，并使用 `nv` 的启动请求进入 Recovery。

首次安装通过 Micro-USB BootROM 启动独立 RAM 维护环境，仅为 `kernel` 和 `system` 开启 MTD 写权限。核对分区几何、原厂引导和原厂内核后，在 `kernel` 末尾的空白擦除块完成单页写入、读回和恢复擦除测试。随后更新现有 `system` UBI 卷，再向 `kernel` 写入跳过坏块的 uImage。实机两份载荷读回均与构建产物一致。

2026-12-11 从 BootROM 启动只读维护镜像，重新备份原厂 `system` 逻辑卷。完整备份为 73,773,056 字节，传输分段与设备端 SHA-256 一致，读取前后不可纠正 ECC 计数均为零。备份和校验清单位于本地 `out/cmcc-mini-s1i/stock-backups/bootrom.5TjMHdjf/`。

离线解析原厂 UBIFS 在 LEB 431 报错。在 QEMU 的 74 MiB 模拟 NAND 分区中，把同一份备份写入 581 LEB 的 `system` 卷后，读回 SHA-256 一致。Linux 成功只读挂载并读完 1,888 个普通文件，随后以读写模式挂载并完成 UBIFS 日志恢复。自制 `system.ubifs` 也通过同样的虚拟写入、回读及挂载验证，共读取 251 个普通文件。

2026-12-11 实机正常断电上电后，原厂 SPL 从 NAND 启动 Linux 7.3.8，并从 `ubi0:system` 挂载 UBIFS 根文件系统。内核约第 12 秒完成 MTD 分区探测，第 24 秒完成 UBI 扫描，第 27 秒启动 `/sbin/init`，第 38 秒建立 USB 管理接口。Mac 通过 DHCP 获得 `192.168.78.2`，管理页和 Wi-Fi 扫描通过检查。蓝牙控制器在根文件系统挂载前请求固件，冷启动日志报文件未找到。设置仍保存在 RAM。实机日志位于 `out/cmcc-mini-s1i/first-install/`。

原厂 Linux 的 `jz_sfc_resources` 和 `sfc_res_init` 请求 100 MHz 的 SFC 时钟，对应约 50 MHz 的 SPI 时钟。`PN26G01AW` 的参数开启了 `0x6b` 四线页缓存读取，原厂还提供较长读取的 DMA 路径。自制内核目前使用 12 MHz 单线 PIO。

NAND 内核现在启用了高精度定时器，使 SPI-NAND 的微秒级状态轮询可以及时唤醒。蓝牙固件和板级 UART 配置也随内核内置，H5 初始化可在 UBI 挂接期间完成。实机从 BootROM 加载新版内核到 RAM，再只读挂载现有 NAND 根文件系统。UBI 挂接从内核第 24.59 秒提前到第 4.01 秒，USB 枚举从第 38.45 秒提前到第 7.50 秒。管理页返回 HTTP 200，蓝牙报告固件版本 `0xaa6c133b`，`hci0` 为 `UP RUNNING`。时间从内核开始计，实机记录位于 `out/cmcc-mini-s1i/boot-optimization/buildroot-console.log`。

同日将 `23ddde8` 构建的新版 `minis1-nand.uImage` 写入测试机的 `kernel` 分区，读回 SHA-256 为 `7816881469275d94f6c2bbab0858dfb10ccf0f5366e5ad832763362ce0078d28`，与写入镜像一致。正常断电上电后，原厂 SPL 从 NAND 加载新版内核。UBI 在内核第 4.01 秒完成挂接，USB 在第 7.41 秒枚举，管理页返回 HTTP 200，`hci0` 为 `UP RUNNING`。烧录和冷启动日志位于 `out/cmcc-mini-s1i/boot-optimization/nand-install/`。

`make BOARD=cmcc-mini-s1i web-upgrade` 额外生成 `recovery/minis1-recovery.uImage` 和 `nand-candidate/CMCC-MINI-S1I-web-upgrade.tar.gz`。网页 `#system` 校验型号、镜像布局和 SHA-256。若 `userdata` 可用空间不足，确认后通过 Micro‑USB 打开 `http://192.168.78.1/`，在 Recovery 重新上传同一个包（最大 48 MiB）。Recovery 会暂存在内存，核对确认 ID 并复验后写入 `system` 和 `kernel`，两项回读通过后清除启动请求。现有分区只提供一套正常系统。

2026-12-11 将启用 `CONFIG_COMPAT_32BIT_TIME` 的 `b2ea0bf` Recovery 写入并回读。实机分别用 `ae63701` 和 `a08fcf7` 验证了从 `#system` 进入 NAND Recovery、经 Micro‑USB 上传、两分区写入回读以及自动启动正常系统。`a08fcf7` 启动后，`/api/firmware-status` 报告 `bootMode=nand`、`settingsPersistent=true`，DLNA 无需手动启动。日志位于 `out/cmcc-mini-s1i/shared-services/a08fcf7/verification/`。

## 原厂系统上的用户态验证

在 Linux 3.10.14 上通过 Micro-USB ADB 连到 `Duros_dev`，用 `GOOS=linux GOARCH=mipsle GOMIPS=softfloat CGO_ENABLED=0` 构建共用的 `cmcc-web`。将程序放到设备 `/tmp` 的临时根目录，以 `CMCC-MINI S1I` 运行并监听设备回环地址。Mac 通过 ADB 转发请求首页收到 HTTP 200。测试结束后清理了程序和转发。

原厂 ALSA 已注册 `internalcodec` 的 `hw:0,0` 播放与录音节点，可通过 `amixer` 读取 `Master`。原厂播放链路使用 48 kHz 单声道，`pcm.aeq` 从 `/etc/aeq/config.ini` 读取十段频率、增益、Q 值及前级增益。原始配置的本地副本位于 `out/cmcc-mini-s1i/stock-probe/stock-aeq.ini`。原厂内核的 `sys_kexec_load` 是弱符号，缺少可用的 kexec 实现。

原厂内核的 `jz_codec_resources` 给出内置编解码器范围 `0x10021000–0x10021130`。`codec_enable_pa_power` 读取 `codec_data` 的 `0x3d0` 与 `0x3d4` 字段控制功放，板级数据为 GPIO 47（PB15）、高电平启用。新版 Linux 7.3.8 由内置 codec 提供 I²S 时钟。实机 RAM 测试已确认扬声器出声，并从内置 ADC 左声道读到变化的音频采样。共用的 AirPlay 和 DLNA 服务从内存运行，Mac「音乐」报告 AirPlay 播放中，DLNA 的 WAV 投播和共用 Web 音量同步通过。

2026-12-11 四路数字麦通过 X1830 DMIC 和 PDMA 接入 ALSA `hw:0,1`，输出为 16 kHz 四声道 S16_LE。实机 RAM 启动后，保持 `cmcc_speaker` 的 48 kHz 播放 PCM 打开，四路均采满 16,000 个样本且持续变化。日志在 `out/cmcc-mini-s1i/voice-port/dmic/concurrent-audio.log`。拾音孔与通道的物理方位仍待标定。CMCC-MINI S1I 已在 Buildroot 启用共用 BlueALSA A2DP 服务。

`3413143` 将 X1830 编解码器的模拟上电序列接为 ADC 和 DAC 的共享供电。本地播放和蓝牙播放此前只有底噪，开启模拟采集的供电后才有正常输出。修正后的 NAND 固件在模拟采集关闭时分别通过直连 PCM 和 `cmcc_speaker` 播放 997 Hz，四路数字麦均采到信号，手机也确认蓝牙音乐清晰。测试日志位于 `out/cmcc-mini-s1i/voice-port/codec-power/`。

`862f6d2` 接入共用 AVRCP 补丁和音量同步任务。签名升级通过 NAND 写入、回读及重启，实体音量键已能带动手机音量条。升级包和日志位于 `out/cmcc-mini-s1i/voice-port/avrcp/`。

SL1 固件使用 S1 的 ARM32「和苗和苗」引擎和两份模型。CMCC-MINI S1I 实测使用与 SL1 清单逐项匹配的引擎及资源，在 MIPS32 上通过 QEMU 7.2 启动。空输入的初始化耗时 2.42 秒，处理 4.096 秒 PCM 的总耗时为 17.20 秒。正式固件改用本机 MIPS 唤醒引擎。日志见 `out/cmcc-mini-s1i/voice-port/wake-runtime/sl1-exact-timing.log`。

单独构建的 MIPS32 glibc 语音服务已在 CMCC-MINI S1I 启动，读取四路 16 kHz PCM，完成 ESPHome Hello 应答和 Sendspin 握手。HA 对话和 Music Assistant 投播仍待实测。测试服务在内存中运行，正式固件仍使用 musl。日志位于 `out/cmcc-mini-s1i/voice-port/ha/`。

## CPU 时钟与 MXU2

原厂 SPL 将 APLL 设为 1.44 GHz，MPLL 设为 1.20 GHz。CPU 时钟选用 APLL，分频系数为 1。沿用原厂 SPL 初始化的 RAM 内核通过时钟框架读到 1,440,000,000 Hz。862f6d2 版 NAND 固件沿用开机时钟。新版从 SPL 实际的 CPU 和 L2 时钟生成 CPUFreq 档位，仅选择 CPU 时钟分频器能精确达到且符合手册第 12.4.2.1 节 CPU/L2 整数比的频率。测试机 L2 为 720 MHz。ondemand 实测空闲 720 MHz，单核负载 1440 MHz，负载结束后恢复 720 MHz。网页单独标注芯片规格 1500 MHz。

7.3.8 板级内核按任务保存和恢复 MXU2 的 32 个向量及控制寄存器。实机用户态向量加法得到 `11 20 -30 40`，信号返回、fork、exec 和两进程 256 次往返切换通过。 [MXU2 工具链及内核说明](https://github.com/gtxaspec/ingenic-mxu/tree/dcb176495d2858073f5d95c7848bc3b996b5e9c5#kernel-requirements)

## 本机原厂唤醒与四麦前端

这台 CMCC-MINI S1I 的原厂系统带有 MIPS32r2 硬浮点 Snowboy 引擎 `libvoice_trigger.so`，使用 `/usr/bin/common.res` 和 `/usr/bin/xiaoduxiaodu_0122.umdl`（小度小度）。构建前使用 `boards/mini-s1/wake/import.sh <解包后的原厂根目录>` 导入经过 SHA-256 校验的模型和私有运行库。构建脚本将其安装到独立的 `/opt/mini-s1-wake`，系统其余部分继续使用 musl。

四麦通过 ALSA `hw:0,1` 采集 16 kHz、S16_LE，通道取平均后送入原厂识别引擎。原厂 `mic.ini` 的 DMIC 增益为 27 dB，复位后恢复寄存器第 9 档。RAM 实机处理 8 秒静音得到 0 次命中，合成普通话关键词命中 1 次。半米处三次真人唤醒均有灯光反馈，随后测试窗口另有一次来源未确认的命中。量产误唤醒率和远场表现仍需独立样本验证。

`four_mic_front_end_alg_server` 加载 `libfour_mic_front_end_alg.so`、`libMNPCSQEDOA.so` 和 `libMNPCVAD.so`。库内有多通道 AEC、降噪和 DOA 入口，前端读取旧内核 `/dev/mic`，板级配置记录通道次序 `0321`。新内核提供 ALSA `hw:0,1`。原厂前端依赖的旧设备接口尚未移植。单区 RGB 灯环可显示整圈唤醒状态，方位可在网页呈现。

## 音量、灯色与校时

板级 HPOUT 初始档位从 12（−21 dB）调到 16（−15 dB），媒体音量继续使用共用的 0–100 设置。在相同媒体音量下重复播放 997 Hz，四路数字麦均测到幅度上升。该结果测量相对增益。灯环的 RGB 输出可在 `#ring` 分别校准为 0–100%，各通道默认 100%，与总亮度相乘。实际色度需在灯罩上标定。

无线 DHCP 的 bound/renew 事件调用共用的 `network-time`。CMCC-MINI S1I 已启用 BusyBox ntpd，测试机通过 Wi-Fi 从 1970 年初始时间校正至当前日期。当前没有可验证的 SoC 结温读数，原厂 RTL8723D 的热计数用于无线射频补偿。详细测试记录位于本地 `out/cmcc-mini-s1i/voice-port/factory-audio/`。


CMCC-MINI S1I 的 ALSA 前端同时采集四路 16 kHz DMIC 与内置 codec 的 48 kHz 扬声器参考。每 10 ms 根据两路 DMA 进度校正采样差，将四麦原始帧和单声道参考送到共用声学服务。SpeexDSP 使用参考消除本机播放回声，单声道结果送入原厂「小度小度」。实机以 12 秒带限噪声播放，稳定阶段唤醒输入的回声功率约下降 17 dB。

在 `#voice` 中暂停播放后可测量房间声学，页面显示的时延包含采集链路时延。贴近四个拾音孔依次测量可将通道映射到上、右、下、左。结果保存在设备的 `acoustics.json`。网页采用四麦十字阵列的名义半径 35 mm 估算方位，以播放／暂停一侧为 0°。实体灯环只有一个 RGB 区域，唤醒时整圈变绿。

### 系统提示音

CMCC-MINI S1I 的操作、开机和唤醒提示音在共用的「声音」页独立设置，并保存到 `sounds.json`。开机音使用固定低增益，每次启动播放一次。麦克风静音与恢复、音量键、蓝牙和网页联网使用对应提示音。「小度小度」命中后播放原厂 `du.mp3` 转换的短音。音频原始路径、校验值和增益见 `rootfs-overlay/usr/share/cmcc-mini-s1/sounds/sources.json`。

原厂应用使用 `mic_open.mp3` 和 `mic_close.mp3`，音量键短音来自 `volume.pcm`。三个提示音在播放流中增加 360 ms 前置静音，给扬声器功放预留建立时间。音量键短音使用固定增益，受「操作提示音」开关控制。

触摸键沿用 CMCC-S1 的动作和长按时长。短按中间电话键进入本机唤醒状态，长按 6 秒开启热点及 Improv BLE 配网。长按播放／暂停 3.5 秒切换蓝牙。同时按住麦克风键和播放／暂停键满 8 秒启动恢复出厂，灯环快闪四下红灯后自动重启，并清除自制固件的设置目录。配网热点使用 `MINI-S1I-Speaker-XXXX`。

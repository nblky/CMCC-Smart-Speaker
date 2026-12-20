# CMCC-S1 双模块候选版 · 2026.12.2-dev-s1rust.31-radio2

本次基于 [PR #1](https://github.com/nblky/CMCC-Smart-Speaker/pull/1) 的驱动移植方案和改装 S1 的 SDIO 枚举记录。PR 基线为 `f0d0535`，无线改动为 `9537e8c`。未整包合并。双模块功能只作用于 CMCC-S1 的 Speaker OS 构建。

## 一份固件识别两种装配

| SDIO 枚举 | 选择结果 | Wi-Fi 与蓝牙 |
| --- | --- | --- |
| `024C:D723` 或 `024C:D724` | 原装 RTL8723DS | 内建 rtw88、Realtek H5 serdev、2 Mbaud、RTS/CTS，保留原装地址恢复 |
| 同卡功能 1 为 `C8A1:0082`，功能 2 为 `C8A1:0182`，均为 class 07 | 改装机实测，对应驱动的 AIC8800D80 分支 | `aicwf_sdio`、`aicbsp_sdio`，BTLPM 和 UART H4，1.5 Mbaud、RTS/CTS |
| `C8A1:9084/9085/9086`，class 07 | 保留 D40N/LN/WN 的匹配，未见该型号实机日志 | 该驱动使用 `aic8800D80N` 目录 |
| 未识别或缺失 | 不启用蓝牙串口，不加载 AIC 模块 | 保留 USB 管理路径 |

两条 SDIO 记录属于同一张卡的两个功能。PR 标题中的 D40 和驱动内部的命名不能直接互换。枚举 ID 足以确定驱动分支，具体封装和硅片版本仍需看丝印或芯片初始化日志。锁定的 [Radxa 源码](../../boards/cmcc-s1/speaker-os/radio/sources.lock) 在 `src/SDIO/driver_fw/driver/aic8800/aic8800_bsp/aicsdio.c` 中选取产品 ID，并通过 `fix-sdio-per-chip-firmware-path.patch` 设置固件路径。D80 带普通版和 H 版 U02 运行文件、蓝牙补丁及配置。上游压缩包未提供早期 U01 的无后缀文件，不承诺对那个版本的支持。未带 RF 测试、IPC 和蓝牙走 SDIO 的替代镜像。

[内核选择器](../../boards/cmcc-s1/speaker-os/radio/combo.c)只在 S1 指定的 SDIO 控制器上启用 UART A。MMC 已初始化同卡各功能后才添加功能 1。AIC 使用独立的 UART 时钟，禁用 Realtek 子节点并拉高 BT_REG_ON。[S38](../../boards/cmcc-s1/speaker-os/S38cmcc-s1-radio) 在用户态等待同卡的第二条 modalias，按需加载 BSP、FDRV 和 BTLPM。蓝牙启动只解锁 AIC 对应的 rfkill。原装机不加载这三个模块，也不启动 hciattach。

[蓝牙接收服务](../../boards/common/rootfs-overlay/etc/init.d/S52cmcc-bluetooth-audio)只开放 SBC 和 AAC。关闭 aptX 及 aptX HD 编译并移除增量构建遗留的共享库。保留 [.30 的自适应 PCM 缓冲](voice-30.md)。手机需重新建立 A2DP 连接后再核对编码。移除两个端点无法保证消除无线接收间隔、解码或调度引起的卡顿。

## 构建和复测

```sh
make BOARD=cmcc-s1 speaker-os-upgrade
make BOARD=cmcc-s1 verify-speaker-os-upgrade verify-speaker-os-target test-speaker-os-radio
make BOARD=cmcc-s1 speaker-os-trial speaker-os-virt-kernel speaker-os-test-tools
d=out/cmcc-s1/speaker-os-radio
t=boards/cmcc-s1/speaker-os/test
python3 "$t/check_board_faults.py" "$d/images/linux.dtb" --dual-radio
python3 "$t/check_kernel_profiles.py" "$d"
python3 "$t/verify.py" "$d" --mode nand
python3 "$t/verify.py" "$d" --mode install
python3 "$t/verify.py" "$d" --mode trial
```

默认 `S1_RADIO=dual`，独立卷为 `cmcc-speaker-os-s1-radio`。原装单模块回归在各条 make 命令中指定 `S1_RADIO=stock`，输出到 `out/cmcc-s1/speaker-os`。构建内核会生成临时模块签名密钥。板载版和试机版分别签名，私钥不进入产物。重新构建会改变包摘要，始终使用同一次构建的内核、设备树和文件系统。

`upgrade/CMCC-S1-speaker-os-web-upgrade.tar.gz` 适用于已安装 Recovery v3 且暂存空间足够的设备。PR 的 `app/webui/internal/fwupgrade` 和 `cmd/cmcc-upgrade` 与本次构建源码一致。实机是否已安装相应 Recovery 要看设备状态。

`trial/images/boot-ram.img` 供临时内存试机，禁用 Meson NAND、UBI 和 UBIFS，使用独立的试机内核与签名模块，默认静音。不要写入 NAND 或上传至网页。普通 `images/boot-ram.img` 仍能访问 NAND。操作说明见[板级手册](../../boards/cmcc-s1/speaker-os/README.md)。

## 本次候选包的验证结果

- 网页包 57,660,764 字节，比 .30 增加约 0.95 MiB。SHA-256 为 `4154669969e2f05b8ae68e7f97e84000169e74a1ed0ab3eb224ac4b16f633316`。
- RAM 试机镜像 37,226,496 字节。SHA-256 为 `823bcaa47d714e5fc9c33844a5564ea09a7f5cf8fe4cc8d7ccff8f46e6fb0d00`。
- 通过内核与启动脚本的 SDIO 回放、267 项设备树属性和引用检查、31 个设备树故障用例及三套内核配置检查。两套板用内核的六个驱动签名均已核验。目标 BlueALSA 在隔离 D-Bus 上只报告 SBC、AAC。
- QEMU 通过静音试机启动、NAND 启动、新版与 .30 Recovery 安装同一候选包，覆盖错误确认、模拟写入失败、读回与设置保留。尚未在实物上验证。

## 真机验收

1. 先在原装机和改装机分别核对 `cat /run/cmcc-s1-radio`、`cat /sys/bus/sdio/devices/*/uevent` 与 `dmesg` 的驱动绑定、固件文件和串口信息。AIC 机检查是否出现找不到固件、签名拒绝、rfkill 超时或 HCI 初始化失败。
2. 确认 `wlan0` 和 `hci0` 枚举、Wi-Fi 联网与蓝牙配对。原装机确认未加载 AIC 模块。核对每台机器的无线身份稳定且互不冲突。
3. 分别用支持 AAC 和只用 SBC 的音源复测连续播放、暂停、恢复、本地语音和 Wi-Fi 同时传输，记录协商编码、接收间隔和欠载。虚拟机使用独立的 virt 内核，不能验证板上 SDIO、串口、共存表现或听感。

## PR 筛选

- 本次吸收无线驱动、构建参数和 H4 启动路径，保留原装 H5。未加入 iperf、iperf3、speedtest-cli-cn、btop 或测速页面。
- 后续可补 DHCP Option 12、Avahi HTTP 广播，沿用带设备尾号的主机名。声学部分优先考虑四麦堵孔辅助校准、定位置信度、灯环平滑、房间测量质量门限和独立房间 EQ。AEC 参考预对齐先测声学时延，避免与 WebRTC 设备延迟重复补偿。
- 保留手动三轮校准、现有按键组合和单实例双词热加载。暂不移植开机自动校准与音乐包、独立常驻语音导出、第二套识别运行库、Go 云端助手、自动创建空 UBI 卷或本机声纹门禁。声纹仍按 RK3588S 集中管理、HA 成员个性化的方向设计。

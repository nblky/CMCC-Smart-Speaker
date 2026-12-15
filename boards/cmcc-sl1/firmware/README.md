# CMCC_SL1 定制 Linux 1

> 本文记录早期验证过程。文中的日志与原厂备份路径供本地查档，现行构建和升级步骤见 [SL1 指南](../README.md)。

本文记录旧版 Linux 启动和 USB 日志实验。当前版本的内核、Buildroot 及 A/B 升级包从[板级构建入口](../README.md)生成。

## 两个独立镜像

| 文件 | 用途 | 本次验收 |
|---|---|---|
| `output/custom1/BOOTIMG1-custom.itb` | FIT 含 Linux 6.12.30、CMCC SL1 设备树和内建 BusyBox/musl 用户空间。根目录在 RAM。内核未启用 MTD、网络和音频 | 对交付 FIT 的两个载荷取 SHA-256，核对 DTB 板名。从 FIT 解出的同一内核在 128 MiB QEMU virt 中启动并验证密码登录。QEMU 使用虚拟机自己的 DTB |
| `output/custom1/ROOTFS1-custom.ubi` | 同一用户空间的持久根卷，目标是能驱动本机 NAND 的内核 | 在 QEMU 中将其加载到 360 个 PEB 的模拟分区，内核挂载 UBIFS 并通过 `switch_root` 将本卷的 `/sbin/init` 作为 PID 1，随后登录并确认根挂载类型 |
| USB 调试接口 | 自制系统提供 CDC ACM 串口终端，密码保存在本机私有目录 | 另一个测试内核启用 Linux `dummy_hcd` 和 `cdc_acm`，载入相同的用户空间。模拟主机端打开 `ttyACM0`，通过 USB 登录，板端会话确认是 `/dev/ttyGS0` |

第一阶段的 FIT 自带完整用户空间，启动它不需要同时写 USRDATA 或 ROOTFS1。板上启动需要原厂加载器接受该 FIT。该文件包含校验哈希，没有厂商签名。实际烧写会替换唯一有内容的 BOOTIMG1；现有标准 Fastboot RAM 启动命令对原厂镜像也超时。实机写入和启动观察见下文。[研究与适配判断](../docs/2026-12-03_公开BSP与定制固件.md)

## 本机使用

构建给自制系统生成了本机专用的 `root` 口令，保存在权限 0600 的 `private/custom1/console-password`，镜像内只保存哈希。如果板上成功启动，应出现产品名 `CMCC SL1 custom Linux console`、USB 串号 `CMCC-SL1-CUSTOM1`。Mac 端打开新出现的 `/dev/cu.usbmodem*`，115200 波特，按回车，输入用户名 `root` 和该口令。这个系统使用串口终端，原厂 ADB 无需参与。RAM 镜像中的运行时修改会在断电后丢失。

在项目根目录核对这次交付的实物，或直接在工作站复测。依赖 Docker、QEMU、Python 3 与 pexpect、U-Boot 的 dumpimage、fdtget 及 lz4。

```sh
(cd output/custom1 && shasum -a 256 -c SHA256SUMS)
python3 firmware/verify-boot.py fit output/custom1/BOOTIMG1-custom.itb private/custom1/console-password
python3 firmware/verify-boot.py ubi output/custom1/ROOTFS1-custom.ubi private/custom1/console-password --sim-kernel work/nandsim-Image
python3 firmware/verify-boot.py usb work/custom1-loop-Image private/custom1/console-password
```

## 从源码重建

本工作区已有口令、构建容器及 Linux 源码卷。新工作区先按 [主线构建说明](../mainline/README.md) 准备 `cmcc-sl1-kbuild:bookworm` 和卷 `cmcc-sl1-kbuild-61230`，按 [UBI 工具说明](../userdata/README.md) 构建 `cmcc-sl1-ubi:3.22`。首次构建可用以下命令生成个人口令。已有口令时跳过生成步骤，以便现有镜像继续使用原凭据。

```sh
mkdir -p private/custom1 output/custom1
(umask 077; set -C; openssl rand -hex 20 > private/custom1/console-password)
(umask 077; set -C; openssl passwd -6 -stdin < private/custom1/console-password > private/custom1/console-hash)
```

依次生成根卷和内置相同根目录的 FIT。UBIFS 的文件系统 UUID、UBI 序列号及私有口令会影响构建结果。

```sh
docker run --rm --platform linux/arm64 --network none \
  -v "$PWD/firmware:/src:ro" -v "$PWD/private/custom1/console-hash:/hash:ro" \
  -v "$PWD/output/custom1:/out" cmcc-sl1-ubi:3.22 sh /src/build-rootfs.sh /hash /out
docker run --rm --platform linux/arm64 --network none \
  -v cmcc-sl1-kbuild-61230:/work -v "$PWD/mainline:/project/mainline:ro" \
  -v "$PWD/firmware:/project/firmware:ro" -v "$PWD/output/custom1:/out" \
  cmcc-sl1-kbuild:bookworm sh /project/firmware/build-fit.sh
(cd output/custom1 && shasum -a 256 BOOTIMG1-custom.itb ROOTFS1-custom.ubi > SHA256SUMS)
```

模拟 NAND 测试使用已有的 [nandsim 测试内核](../userdata/README.md)。USB 回环测试内核由本次 FIT 的内核配置额外启用 `CONFIG_USB`、`CONFIG_USB_DUMMY_HCD`、`CONFIG_USB_ACM`，沿用相同的内建 `rootfs.cpio`。本机副本位于 `work/custom1-loop-Image`。更新用户空间后应同时重编测试内核。

## 2026-12-03 实机单刷记录

01:28，主机将 2,519,060 字节的自制 FIT 按擦除态 FF 补齐到 6,029,312 字节，经原厂 Fastboot 写入 BOOTIMG1，发送、写入和重启均返回 OKAY。写入数据只涉及 BOOTIMG1。第一次重启后的观察窗口内没有捕获自制系统的 CDC ACM 接口，随后机主不按键断电重启，报告指示灯不变或全灭。自制系统尚无板端执行证据；本版未启用声卡和厂商灯效。已验证原厂 BOOTIMG1 恢复文件与同机分区的 SHA-256 一致。实机日志（`../output/custom1/board-20261203-012835.log`）

01:35，直接写回原厂整分区镜像后，Fastboot 返回 OKAY，音箱未恢复联网。01:39 重试时先擦除整个 BOOTIMG1，再写入原厂 4,894,720 字节的页对齐镜像。重启约 17 秒后，原局域网地址响应，同机 MAC 匹配，复测三次 ping 全部成功。Fastboot 对 max-fetch-size 的查询返回空值，本轮没有设备端读回校验。两次尝试同时改变了擦除步骤和写入长度，尚无法单独归因。恢复日志（`../output/custom1/restore-20261203-013251.log`）

01:54，先擦除 BOOTIMG1，再写入修正 LZ4 尾部的 FIT（2,519,064 字节，按 NAND 页补齐至 2,521,088 字节）。Fastboot 对擦除、写入和重启均返回 OKAY，随后从 USB 总线消失。Mac 在接下来的 100 秒内没有看到预期的 CDC ACM 接口。机主随后松开按键、断电并正常上电，超过一分钟仍未出现该接口。本次同时改动了压缩载荷格式和写入方式。板端没有输出可用于区分 FIT 加载、内核执行和 USB 初始化这几个阶段。刷写与重启日志（`../output/custom1-bsp-lz4/board-20261203-015406.log`） · 冷启动 USB 记录（`../output/custom1-bsp-lz4/cold-boot-usb-0154.log`）

01:58，按键上电时 Mac 先捕获到 BROM，随后识别到原厂 Fastboot。擦除 BOOTIMG1 并写回同机原厂页对齐镜像后，设备应答重启，约 12 秒后原局域网地址响应，MAC 与备份记录一致。随后三次 ping 均收到回复。本轮恢复核验覆盖主机侧镜像哈希、Fastboot 应答与实机联网。本轮恢复日志（`../output/custom1-bsp-lz4/restore-20261203-015843.log`）

## 只用 USB 数据线读取内核日志

另一个独立的诊断 FIT 为 `output/usb-log/BOOTIMG1-usb-log.itb`。Linux 6.12.30 内建 CDC ACM gadget 和 `ttyGS0` 内核控制台，USB 控制器就绪后可以向 Mac 转发内核消息。内置的 PID 1 每三秒写入一条 `CMCC_SL1_USB_LOG pid=1 tick=…`。主机连接较晚时，缓冲区可能只保留部分消息。QEMU 的虚拟 USB 主机收到了内核日志和 PID 1 标记；板上测试结果见下文。

在项目根目录执行以下命令可重建与复测。模拟器从交付 FIT 解出内核，使用 QEMU 的设备树，以模拟 USB 主机读取 `/dev/ttyACM0` 上的输出。模拟控制器模块只随测试附加文件系统载入。实机镜像只提供日志输出。

```sh
mkdir -p output/usb-log
docker run --rm --network none -v cmcc-sl1-kbuild-61230:/work \
  -v "$PWD:/project:ro" -v "$PWD/output/usb-log:/out" cmcc-sl1-kbuild:bookworm \
  sh /project/firmware/usb-log/build.sh
python3 firmware/usb-log/verify.py output/usb-log
```

Mac 可以提前运行 `python3 firmware/usb-log/capture.py --seconds 120`。它匹配 USB ID `0525:a4a7` 和序列号 `CMCC-SL1-USBLOG`，将收到的字节写到标准输出。原厂系统使用自己的 USB 配置。此方法观察的是运行该诊断 FIT 时的 Linux 消息。原厂 FIT 加载前的输出以及 USB 初始化前已停住的内核，需要另外的观测手段。

2026-12-03 02:16，原厂 Fastboot 成功擦除 BOOTIMG1，写入页对齐的诊断镜像并应答重启。Mac 在重启前已开始监听；自动重启及机主断电后不按键上电，两次观察都超过一分钟，均未见诊断 USB 枚举，内核日志为 0 字节。随后按键上电能在同一物理口观察到 BROM 和原厂 Fastboot。02:19 写回同机原厂 BOOTIMG1，重启约 12 秒后原 IP 响应，MAC 匹配，随后三次 ping 都收到回复。故障仍可能发生在 FIT 加载、内核早期或 USB 初始化。刷写（`../output/usb-log/board-20261203-021615/flash.log`） · USB 枚举（`../output/usb-log/board-20261203-021615/usb.log`） · 恢复（`../output/usb-log/board-20261203-021615/restore.log`） · 联网复测（`../output/usb-log/board-20261203-021615/network.log`）

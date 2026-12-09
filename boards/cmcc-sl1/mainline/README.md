# CMCC_SL1 主线 Linux USB 启动验证包

第一版使用 Linux 6.12.30、专用 DTB 和内建 initramfs。PID 1 启动后建立 CDC ACM，并每两秒从音箱的 USB 数据口发送实际内核版本、设备树板名和 PID。Mac 上的虚拟串口使用原有 USB 线。

## 实机与模拟器结果

| 阶段 | 2026-12-02 实测结果 |
|---|---|
| ARM64 镜像 | 完成编译，FIT 包含内核及本机 DTB，载荷采用 SHA-256。未附原厂私钥签名 |
| QEMU virt | 128 MiB、双核 Cortex-A53。进入 /init，PID 为 1，注册 ACM 配置成功。此测试使用 QEMU 设备树，不覆盖 MT8516 USB PHY |
| 原厂 Fastboot | 实机 0e8d:201c，协议 0.5。将完整 FIT 发送到 RAM，收到 OKAY。两次标准 boot 请求均超时。对同机原厂签名 BOOTIMG1 重做对照，下载同样成功，boot 同样超时，随后 getvar version 返回 0.5 |
| 板上运行 | 尚未收到板端 USB 启动报告。备份中 UBOOT 的 Fastboot 注册表没有标准 boot 项。新内核及 PHY 在实机上的运行情况有待独立验证 |
| 存储 | 本次测试调用 Fastboot 下载及 RAM 启动命令，未执行写分区操作。测试内核未编入 MTD/MMC，根目录来自内建 initramfs |

## 核对启动结果

从解压目录执行以下命令。Mac 需要 Python 3 和 pyserial。程序按 USB 标识和串号筛选 CDC 端口，并检查设备发回的整行内容。

```sh
python3 mainline/watch_usb.py --seconds 90
```

验收行是 `CMCC_SL1_INIT_OK kernel=6.12.30-cmcc-sl1-usb1 board=CMCC SL1 pid=1`。原厂 Fastboot 的 USB 标识是 0e8d:201c，实验系统枚举为 1d6b:0104，产品串为 CMCC SL1 mainline boot probe。若仍停留在 Fastboot，松开所有按键，断电后正常上电可退出本次 RAM 实验。

离线检查原厂 UBOOT 的 AArch64 指令，在文件偏移 0x15534 至 0x155CC 看到 getvar、download、flash、erase、重启及厂商继续启动等命令的注册。下载处理程序和启动动作是两个阶段，厂商继续启动命令能否按本机要求引导该测试 FIT 仍待确认。GPT 的备用 BOOTIMG2、TEE2 和 ROOTFS2 都是擦除态，Fastboot 的 current-slot、slot-count 和 has-slot 查询均返回空值。已有备份可以逐字节重建原厂 BOOTIMG1。本版属于硬件启动候选，直接写活动槽会替换唯一已有的内核，需要单独安排恢复和测试。

## 镜像内容

- `release/cmcc-sl1-usb.itb` 是 FIT 格式的测试镜像。内核加载地址 0x40080000，DTB 加载地址 0x44000000。主线内核未启用音频、Wi-Fi 或 NAND。
- `release/Image` 和 `release/cmcc-sl1.dtb` 用于能够分别加载 AArch64 Image 与设备树的开发加载器。实际生效的配置在 `release/kernel.config`。
- `release/qemu-virt.log` 和 `release/fastboot-ram.log` 保留模拟器与实机的原始观察。模拟器产生的板名为 linux,dummy-virt。

## 重建

在原生 ARM64 的 Linux Docker 环境或 Apple Silicon Docker Desktop 上，从解压目录执行。依赖包括 Docker、curl 和 tar。容器内编译器为 Debian Bookworm GCC。本机校验过源码归档和产物，工具链包更新后构建字节可能变化。

```sh
set -eu
mkdir -p work output
curl -fL https://cdn.kernel.org/pub/linux/kernel/v6.x/linux-6.12.30.tar.xz -o work/linux-6.12.30.tar.xz
(cd work && echo 'df046a48971e40ce0b2e003e7e55b6b1e7da2912120eb216d5d6c8450c9cf82e  linux-6.12.30.tar.xz' | shasum -a 256 -c -)
docker build --platform linux/arm64 -t cmcc-sl1-kbuild:bookworm - < mainline/Containerfile
docker volume create cmcc-sl1-kbuild-61230
docker run --rm -v cmcc-sl1-kbuild-61230:/work -v "$PWD/work/linux-6.12.30.tar.xz:/src.tar.xz:ro" cmcc-sl1-kbuild:bookworm tar -C /work -xJf /src.tar.xz
docker run --rm --network none -v cmcc-sl1-kbuild-61230:/work -v "$PWD/mainline:/project:ro" -v "$PWD/output:/output" cmcc-sl1-kbuild:bookworm sh /project/build.sh
```

复跑 QEMU 时可用以下命令，看到 ACM_CONFIGURED 后用 Ctrl-A、X 退出。

```sh
qemu-system-aarch64 -M virt -cpu cortex-a53 -m 128M -smp 2 -nographic -kernel release/Image -append 'console=ttyAMA0 rdinit=/init'
```

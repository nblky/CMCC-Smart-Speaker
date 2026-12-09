# CMCC-SL1

MT8516、128 MiB DDR、128 MiB NAND。SPL／U-Boot、Linux 7.3 内核补丁和设备树、无线、音频、面板、投播及语音构建源码位于 `firmware/`。本地开发基线来自旧 CMCC_SL1 仓库的 `cmcc-sl1` 提交 `1b16638`，并带入此后用于 SL1 的无线与媒体服务修改。Web 后端和前端由两款音箱共用的 `app/webui` 提供。

## 构建候选版

主机需要 Docker、`shasum`、`ubireader_extract_files`（Python 包 `ubi-reader`）和 `unsquashfs`（SquashFS 工具）。从旧工作区 `output/` 取得下面两份基线。构建会按 `baseline.SHA256SUMS` 验证它们。

| 输入变量 | 旧工作区相对路径 | 内容 |
| --- | --- | --- |
| `SL1_BOOT_FIT` | `output/sl1-provision-20261206/BOOTIMG2.itb` | Linux 7.3.0、initramfs 和设备树 |
| `SL1_ROOTFS_UBI` | `output/sl1-web-startup-20261207/ROOTFS2.ubi` | 上次在 SL1 上运行的服务卷，含 Wi-Fi、DLNA、AirPlay、蓝牙和本地唤醒资源 |

在统一仓库根目录运行。

```sh
make firmware BOARD=cmcc-sl1 \
  SL1_BOOT_FIT="/path/to/CMCC_SL1/output/sl1-provision-20261206/BOOTIMG2.itb" \
  SL1_ROOTFS_UBI="/path/to/CMCC_SL1/output/sl1-web-startup-20261207/ROOTFS2.ubi"
(cd out/cmcc-sl1 && shasum -a 256 -c SHA256SUMS)
```

`make sl1-web BOARD=cmcc-sl1` 可单独构建 Web。如果 UBI Reader 装在虚拟环境中，可用 `UBI_EXTRACT=/path/to/bin/ubireader_extract_files` 指定。Buildroot 2026.02.3 的 ARM64 构建使用独立 Docker 卷 `cmcc-speaker-sl1-arm64`，与 S1 共用下载缓存。

候选版使用 Buildroot 编译新的 ARM64 Web 程序，把程序和 SL1 专用启动、配网脚本放入原有服务 SquashFS 结构，再生成 ROOTFS2 UBI。Linux initramfs、驱动模块和现有投播／语音可执行程序沿用 SL1 基线，整个用户空间从源码改用 Buildroot 仍是后续工作。构建输入和固件产物保存在本地。

| 输出目录 `out/cmcc-sl1/` | 对应内容 |
| --- | --- |
| `BOOTIMG2.itb` | 配套 FIT，分区容量 5.75 MiB |
| `ROOTFS2.ubi` | 替换 Web 服务后的 UBI，分区容量 45 MiB |
| `SHA256SUMS` | 两份分区镜像的 SHA-256 |

此目标面向已运行自制 U-Boot 的 SL1 测试机。原有主 UBOOT 与分区布局由 SL1 板级引导流程提供。实机 USB 管理页地址为 `http://192.168.77.1/`。

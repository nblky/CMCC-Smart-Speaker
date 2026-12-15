# CMCC_SL1 的 USRDATA 与上游构建脚本对照

> 本文记录早期验证过程。文中的日志与原厂备份路径供本地查档，现行构建和升级步骤见 [SL1 指南](../README.md)。

2026-12-03 在本机整片备份上完成提取、构建与模拟验证。参考版本为上游 `47bace1b5915b3be80ab8858add6a92725b09cc2`。该版本支持的设备为叮咚 mini2 LS-TOP2，脚本针对其 2018 基线。上游构建接收现成的 ARM64 `adbd` 和静态 `dropbearmulti`，其余功能由卷内配置、脚本及原厂系统的启动行为共同提供。[上游构建脚本](https://github.com/duanyudan86/mt8516-speaker-firmware/blob/47bace1b5915b3be80ab8858add6a92725b09cc2/tools/root-bootstrap/build_userdata_universal.sh)

## 功能对照

| 上游功能 | CMCC_SL1 的证据 | 本次交付 |
|---|---|---|
| UBIFS、UBI 与基线标记 | GPT 和两份 UBI 卷表已校验 | 按本机卷表生成 `useradata`，写入本机版本标记 |
| USB ADB、RNDIS | 原厂有 `adbd` 和 USB gadget 脚本，服务单元指定 `xxx.target`。默认启动目标为 `multi-user.target` | 包含从本机提取的 `adbd`。尚未确认原厂支持通过数据卷的正式配置启用 USB 调试 |
| SSH 与 root 登录环境 | 上游使用 Dropbear 并改变登录环境 | 包含从源码编译的静态 Dropbear 2024.86，关闭服务端密码认证。在模拟器运行版本查询，未进行板上 SSH 登录 |
| Wi-Fi 配网与自连 | 本机 ROOTFS1 有 `wpa_supplicant`、`wpa_cli` 和 `udhcpc`，原厂回滚后已实测联网 | 上游配网脚本依赖其启动环境。自制卷未配置自动联网 |
| ZRAM、VM 参数和挂载选项 | 上游指定 96 MiB ZRAM，并调整内存参数。本机 DTB 声明 128 MiB RAM | 未在本机原厂内核验证压缩交换设备或内存收益 |
| 停云服务、缩减常驻进程 | 本机 `dingdong.service` 依赖 `appmainprog.service` 与蓝牙服务 | 未验证裁剪后音频、按键和原厂应用是否可用 |
| 备用槽扩容 | 本机 BOOTIMG2、ROOTFS2 在备份中为擦除态 | 上游的初始化工具会另写备用分区，超出只刷 USRDATA 的范围 |
| 清除个体数据 | 原厂 USRDATA 有文件系统内容 | 干净开发镜像从空目录构建。同机恢复镜像另外保留整份原分区 |

原厂 ADB 单元（`../baseline/android-tools-adbd.service`） · 原厂应用单元（`../baseline/dingdong.service`） · 原厂基线和分区（`../固件基线.md`）

## 分区和卷

| 项目 | 从同机备份读出 | 自制镜像 |
|---|---|---|
| GPT 字节区间 | `[0x06bc0000, 0x07ee0000)`，20,054,016 字节，153 PEB | UBI 文件占 17 PEB，2,228,224 字节 |
| 页 / PEB / LEB | 2,048 / 131,072 / 126,976 字节 | 相同 |
| VID / 数据偏移 | 2,048 / 4,096 字节 | 相同 |
| UBI 卷 | `useradata`，ID 0，dynamic，预留 129 LEB，flags 0 | 相同。上游叮咚脚本设置 autoresize |
| UBIFS 超级块 | 模拟挂载报告最大 952 LEB | 构建上限设为本机卷大小 129 LEB |
| PEB 分布 | 2 个布局块、50 个数据块、101 个只有 EC 头的块 | 2 个布局块、15 个数据块 |

## 验证记录

1. 解扰 65,536 页原始 NAND，重算整片哈希和 GPT CRC，取出 USRDATA。恢复镜像与此前独立提取的同机分区逐字节相等，SHA-256 为 `5992127424b85292b22452c6491e0457a14875da37eab2b0ae0284e5f919764b`。
2. 读取同机 ROOTFS1 的 `/usr/bin/adbd`，SHA-256 为 `441953420d4ebba5d4e21b47fdb4dfbb9522db3dbcdb4b40b9b811c46322e5ab`。该值与上次在挂载卷上的校验一致。此前的文件对照（`../原厂USB-ADB/comparison.json`）
3. 在隔离 ARM64 环境核验 Dropbear 源码哈希，编译静态程序并封装 UBI。本次交付镜像 SHA-256 为 `654570efe38e69b148b11f5f809d5f554f23bc8a9d053a58250ea2f61f82e55e`。模拟挂载后，版本文件、两个程序和许可证的哈希均通过，Dropbear 返回 `Dropbear v2024.86`。[构建与复核命令](../userdata/README.md)
4. 同机原分区的离线文件列表工具在 LEB 18 报错。改用 Linux 6.12.30 模拟 NAND，内核成功只读挂载，根目录可读，并提示原卷需要回放日志，因只读挂载而延后。此项验证未覆盖卷中每个文件，也未改写备份。
5. 先前的 ROOTFS1 实机实验曾出现启动异常，回滚后恢复联网。本次两份 USRDATA 均只在模拟器挂载。原厂开机后能否从 USB 枚举 ADB，仍缺少本机支持的启动设置和实机成功记录。先前实机记录（`../原厂USB-ADB/README.md`）

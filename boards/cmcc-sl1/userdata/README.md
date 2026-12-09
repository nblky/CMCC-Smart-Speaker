# 构建 CMCC_SL1 的 USRDATA

适用于构建号 `20190420022455` 的同机备份。开发镜像将原厂 `adbd`、自行编译的 ARM64 静态 `dropbearmulti`、Dropbear 许可证和载荷校验表放在卷内的 `cmcc-sl1/`，在 `etc/baseline-version` 写入版本。两个程序供自建系统调用。整卷替换会清空原有用户数据，当前开发镜像本身无法开启原厂 USB ADB。

以下命令均在项目根目录执行。本机已保存构建输入及恢复文件，可直接从第二节重建。

## 从同机备份准备输入

使用 Python 3.11 或更高版本。解扰后校验整片 NAND 的 SHA-256，重新计算 GPT 表头和条目 CRC，取出 ROOTFS1 与 USRDATA，并对照同机分区哈希。下列命令使用本工作区的原始备份路径。其他工作区可将第一个参数指向同一份备份。

```sh
python3 tools/extract_stock.py \
  ../备份-20261202-UzBDbK/ESMT_F59L1G81MB_nand_raw_2112.bin private/recovery
python3 tools/inspect_userdata.py private/recovery/USRDATA-stock.bin
```

准备 `ubi-reader` 的命令行工具后，从同机 ROOTFS1 提取 ADB，并下载 Dropbear 的发布源码。构建脚本会检查这两份输入的 SHA-256。

```sh
mkdir -p private/inputs
ubireader_list_files -p 131072 -C /usr/bin/adbd -D private/inputs/adbd private/recovery/ROOTFS1-stock.bin
curl -fL https://matt.ucc.asn.au/dropbear/releases/dropbear-2024.86.tar.bz2 \
  -o private/inputs/dropbear-2024.86.tar.bz2
```

## 生成镜像

苹果芯片 Mac 或带 ARM64 容器支持的 Linux 均可使用 Docker。编译 Dropbear 时关闭服务端密码认证。镜像不包含主机密钥、登录凭据、启动服务或本机配网资料。原厂动态链接的 `adbd` 依赖与该固件兼容的用户空间。

```sh
mkdir -p output
docker build --platform linux/arm64 -t cmcc-sl1-ubi:3.22 - < userdata/Containerfile
docker run --rm --platform linux/arm64 --network none \
  -v "$PWD/userdata:/src:ro" -v "$PWD/private/inputs:/inputs:ro" -v "$PWD/output:/out" \
  cmcc-sl1-ubi:3.22 sh /src/build_userdata.sh /inputs /out
python3 tools/inspect_userdata.py output/CMCC_SL1-USRDATA-devtools.ubi
```

提交的交付记录列出本次 UBI 的 SHA-256。重新封装会生成新的 UBI 序列号和 UBIFS UUID，可以用卷内的 `cmcc-sl1/SHA256SUMS` 核对载荷。

## 验证模拟 NAND 的挂载

验证使用 `qemu-system-aarch64`，需要带内建 NANDSIM、UBI、UBIFS、virtio-blk 和 initramfs 支持的 ARM64 测试内核。本工作区保存了经验证的 Linux 6.12.30 测试内核 `work/nandsim-Image`，SHA-256 为 `efd38164e603ba45ff6b911cc6fd0c02e21f58476721eae007816708fa3d9f93`。主线板级 USB 测试包中的内核配置不同。

```sh
sh userdata/verify-qemu.sh work/nandsim-Image output/CMCC_SL1-USRDATA-devtools.ubi
sh userdata/verify-qemu.sh work/nandsim-Image private/recovery/USRDATA-stock.bin stock
```

模拟器创建与本机 USRDATA 等大的 153 PEB 分区，将输入作为只读虚拟磁盘接入。内核挂载 `ubi0:useradata`，检查预留块数和载荷，成功时输出 `CMCC_SL1_USRDATA_VERIFIED`。原厂恢复镜像另外校验整分区哈希并试读根目录。测试范围及原厂卷日志状态见[验证记录](../docs/2026-12-03_USRDATA-CMCC_SL1-report.md)。

## 适配当前在用的原厂系统

`stock-services` 配置针对实机运行过的 `20190830124003` ROOTFS。它保留已验证的 USB ADB 测试标记，由原厂系统启动自己的 `adbd`。镜像内的 Dropbear 仅支持公钥验证。Wi-Fi 配置、公钥和主机密钥由每台音箱单独保存。整卷替换前，先备份现有数据，包括希望迁移的 Wi-Fi 配置。

```sh
docker run --rm --platform linux/arm64 --network none \
  -v "$PWD/userdata:/src:ro" -v "$PWD/private/inputs:/inputs:ro" -v "$PWD/output:/out" \
  cmcc-sl1-ubi:3.22 sh /src/build_userdata.sh /inputs /out stock-services
python3 tools/inspect_userdata.py output/CMCC_SL1-USRDATA-stock-services.ubi
sh userdata/verify-qemu.sh work/nandsim-Image output/CMCC_SL1-USRDATA-stock-services.ubi stock-services
```

镜像内的 systemd 单元位于 `/data/cmcc-sl1/systemd`。要在一次开机期间启用服务，先由有权限的管理员通过 USB ADB 将 Wi-Fi 配置放到 `/data/etc/wpa_supplicant.conf`，将 SSH 公钥放到 `/data/root/.ssh/authorized_keys`，并把这两个文件的权限设为 `0600`。然后链接并启动所需单元。

```sh
adb shell 'systemctl --runtime link /data/cmcc-sl1/systemd/*.service'
adb shell 'systemctl start cmcc-sl1-dhcp.service cmcc-sl1-ssh.service'
```

DHCP 单元会同时启动 Wi-Fi 单元。SSH 单元在自己的挂载命名空间里使用保存于 `/data` 的 Root 主目录，并在首次启动时生成该机的主机密钥。原厂 systemd 的搜索路径以根文件系统和 `/run` 为主，上述手动链接仅作用于当前开机周期。实机已验证上游原始镜像的 USB ADB，专用镜像目前通过了模拟 NAND 挂载和内容校验。

### 自定义启动脚本

`stock-services` 镜像包含 `/data/boot.sh` 和空的 `/data/autostart.d/`。脚本按 `C` 区域设置的文件名顺序运行目录下可执行的 `*.sh`。单个脚本失败时会记录退出码并继续运行后续脚本，最后将失败报告给 systemd。

原厂 `systemd-remount-fs.service` 通过 `/etc/data-ubi-mnt.sh` 挂载 `/data`，然后将 `/data/var` 绑定挂载到 `/var`。该脚本没有自定义启动入口，原厂 systemd 的单元搜索路径也没有 `/data` 或 `/var`。`cmcc-sl1-autostart.service` 在挂载步骤之后运行。镜像只提供单元文件，可以通过 USB ADB 为当前开机周期加载和启动。

```sh
adb shell 'systemctl --runtime link /data/cmcc-sl1/systemd/cmcc-sl1-autostart.service && systemctl start cmcc-sl1-autostart.service'
```

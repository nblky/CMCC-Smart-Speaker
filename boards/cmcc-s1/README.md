# CMCC-S1

Amlogic A113X（Meson AXG），256 MiB RAM、256 MiB NAND。板上有 RTL8723DS、NTP8810 功放、四路 PDM 麦克风和 12 颗 RGB 灯。正常系统从 `boot` 加载 Linux，挂载 `system` 分区上的 UBIFS 根卷。USB NCM 管理地址为 [192.168.78.1](http://192.168.78.1/)。[返回项目首页](../../README.md)

## 构建带 Recovery 的安装包

从仓库根目录执行。先准备[通用构建环境](../../README.md)、主机上的 `fdtput`、解包后的 S1 原厂根目录，以及与该板匹配的三个原厂引导文件。`STOCK_DIR` 下应有 `u-boot.bin.usb.bl2`、`u-boot.bin.usb.tpl` 和 `boot-multidtb.img`。`AML_PACKER` 指向可执行的 Linux x86_64 版 `aml_image_v2_packer_new`。

首次导入会从 `usr/lib` 和 `etc/sai_swos/sai_config` 读取原厂库与模型，校验后存入 `.cache/cmcc-factory-wake/`。[唤醒资源清单](../../package/cmcc-factory-wake/assets.sha256)

```sh
python3 tools/import-factory-wake.py /path/to/s1-rootfs
```

**仅在首次建立自己的签名密钥时执行下一条命令。** 已安装的系统与 Recovery 通过公钥识别可用的升级包。换机构建时先恢复原密钥目录中的 `private` 和 `public`，再继续构建。

```sh
make BOARD=cmcc-s1 recovery-key CMCC_S1_KEY_DIR=.cache/cmcc-s1-upgrade-key
```

每次发布先构建包含公钥的根文件系统和内核，再打包。示例使用当前内核版本，`FIRMWARE_VERSION` 按本次发布填写。

```sh
make -j2 BOARD=cmcc-s1 JOBS=8 rootfs kernel \
  CMCC_S1_KEY_DIR=.cache/cmcc-s1-upgrade-key
make BOARD=cmcc-s1 recovery-upgrade \
  CMCC_S1_KEY_DIR=.cache/cmcc-s1-upgrade-key \
  FIRMWARE_VERSION=7.3.8-local.1 KERNEL_RELEASE=7.3.8 \
  STOCK_DIR=/path/to/stock-boot-components \
  AML_PACKER=/path/to/aml_image_v2_packer_new
(cd out/cmcc-s1/recovery-upgrade && shasum -a 256 -c SHA256SUMS)
```

`recovery-upgrade` 直接使用 `out/cmcc-s1/kernel/`、`out/cmcc-s1/rootfs/` 和 Buildroot 构建卷中的文件。产物位于 `out/cmcc-s1/recovery-upgrade/`。

| 文件 | 用途 |
| --- | --- |
| `CMCC-S1-recovery-install.img` | USB Burning Tool 首刷，包含配套的 Recovery 和设备树 |
| `CMCC-S1-web-upgrade.tar.gz` | `#system` 网页升级，包含签名清单、内核启动镜像和 UBIFS 根卷 |
| `recovery-ram-test.img` | 从内存启动测试 Recovery，只读检查 `data` 中暂存的升级包 |

## 安装与升级

1. **首刷**。先备份本机分区，使用 USB Burning Tool 加载 `CMCC-S1-recovery-install.img`。选择按分区写入，关闭全盘擦除，保留本机 `data`。安装会替换原厂 Recovery。写入项为 `_aml_dtb`、`boot`、`system` 和 `recovery`。[烧录清单](recovery/aml-burn.conf)
2. **确认启动**。正常上电后打开[系统页](http://192.168.78.1/#system)，检查版本、持久化存储和升级状态。Wi-Fi、配对和面板设置保存在 `data` 的 `cmcc-s1-settings` 目录。数据卷挂载失败时，设置暂存在 RAM。
3. **后续更新**。上传同一密钥签名的 `CMCC-S1-web-upgrade.tar.gz`。校验型号和版本后确认安装，保持供电。系统将包暂存到 `data`，通过 `misc` 请求 U-Boot 启动 Recovery。Recovery 复验 Ed25519 签名和 SHA-256，依次写入 `system` 的 `rootfs` 卷与 `boot`，读回校验成功后清除升级请求。

网页升级的写入范围是 `system` 和 `boot`。更新独立 Recovery 或 `_aml_dtb` 需要对应的 USB 安装包。BL301 调频实验涉及引导组件，相关代码位于 [bootloader/bl301](bootloader/bl301/) 和 [dvfs](dvfs/)。

## 开发镜像

完成原厂唤醒资源导入后，运行 `make -j2 BOARD=cmcc-s1 firmware` 可在 `out/cmcc-s1/images/` 生成 `boot-ram.img`、`boot.img`、`system.ubi` 和 `linux.dtb`。RAM 镜像包含内核、压缩的根文件系统和设备树，加载窗口为 `0x06000000` 至 `0x08ffffff`，总大小上限 48 MiB。[镜像生成脚本](make-images.py)

旧的 `make BOARD=cmcc-s1 upgrade` 同样需要 `STOCK_DIR` 和 `AML_PACKER`，生成 `CMCC-S1-buildroot-update.img`，只写 `boot`、`system` 和 `_aml_dtb`。需要网页升级的设备使用前面的 `recovery-upgrade` 流程。

## 音频、按键与灯环

- 扬声器以 48 kHz 播放。NTP8810 驱动在准备播放时写入原厂 50 条 EQ 系数，十段用户 EQ 在 PCM 层处理。选择「原厂」会让用户层直通。蓝牙串口配置为 2 Mbaud、RTS/CTS。[内核构建脚本](linux/build.sh)
- `#sound` 的主音量为 0–100，触摸音量键按 12 档调节，橘色灯珠数量对应档位。短按电话键唤醒，长按 6 秒配网。长按播放／暂停键 3.5 秒切换蓝牙。短按麦克风键静音，长按 8 秒恢复出厂设置。[按键定义](../../app/webui/speaker_keys.go) · [提示音来源](rootfs-overlay/usr/share/cmcc-s1/sounds/sources.json)
- 麦克风以 16 kHz 采集，播放参考来自 TDM-C 回采。`#voice` 的房间扫频用于测量声学响应，方向校准用于绑定四个拾音孔。按上、右、下、左逐一测量，播放／暂停一侧为 0°。结果存入 `acoustics.json`。[声学处理](../../app/webui/internal/acoustics/)

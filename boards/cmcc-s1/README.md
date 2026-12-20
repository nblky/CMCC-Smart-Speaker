# CMCC-S1

Amlogic A113X（Meson AXG），256 MiB RAM、256 MiB NAND。板上有 RTL8723DS、NTP8810 功放、四路 PDM 麦克风和 12 颗 RGB 灯。正常系统从 `boot` 加载 Linux，挂载 `system` 分区上的 UBIFS 根卷。USB NCM 管理地址为 [192.168.78.1](http://192.168.78.1/)。[返回项目首页](../../README.md)

## CMCC Speaker OS 开发镜像

`make BOARD=cmcc-s1 speaker-os-upgrade` 提供独立的 ARM64 精简系统与 v3 网页包，采用 Rust 混音器、Go 内嵌管理页和 sherpa-onnx。此路径不要求导入原厂唤醒资源。构建方式、内存测量、镜像区别和待测项见 [Speaker OS 说明](speaker-os/README.md)。本页后续命令用于原有固件。

## 构建带 Recovery 的安装包

从仓库根目录执行。先准备[通用构建环境](../../README.md)、主机上的 `fdtput`、解包后的 S1 原厂根目录，以及与该板匹配的三个原厂引导文件。`STOCK_DIR` 下应有 `u-boot.bin.usb.bl2`、`u-boot.bin.usb.tpl` 和 `boot-multidtb.img`。`AML_PACKER` 指向可执行的 Linux x86_64 版 `aml_image_v2_packer_new`。

首次导入会从 `usr/lib` 和 `etc/sai_swos/sai_config` 读取原厂库与模型，校验后存入 `.cache/cmcc-factory-wake/`。[唤醒资源清单](../../package/cmcc-factory-wake/assets.sha256)

```sh
python3 tools/import-factory-wake.py /path/to/s1-rootfs
```

普通构建与新版 Recovery 均不需要升级密钥。旧版项目系统支持[专用机内迁移测试包](../../docs/s1-migration.md)和[原有 USB 过渡流程](../../docs/transition.md)。原厂系统按本页首刷。

只制作网页包和校验清单时执行 `make BOARD=cmcc-s1 release`。内核版本自动从 `kernel.release` 读取。下面是额外构建 USB 安装包的示例，`FIRMWARE_VERSION` 可省略以使用项目统一版本。

```sh
make -j2 BOARD=cmcc-s1 JOBS=8 recovery-upgrade \
  FIRMWARE_VERSION=2026.12.1-dev \
  STOCK_DIR=/path/to/stock-boot-components \
  AML_PACKER=/path/to/aml_image_v2_packer_new
(cd out/cmcc-s1/recovery-upgrade && shasum -a 256 -c SHA256SUMS)
```

`recovery-upgrade` 直接使用 `out/cmcc-s1/kernel/`、`out/cmcc-s1/rootfs/` 和 Buildroot 构建卷中的文件。产物位于 `out/cmcc-s1/recovery-upgrade/`。

| 文件 | 用途 |
| --- | --- |
| `CMCC-S1-recovery-install.img` | USB Burning Tool 首刷，包含配套的 Recovery 和设备树 |
| `CMCC-S1-web-upgrade.tar.gz` | `#system` 网页升级，包含清单、SHA-256、内核启动镜像和 UBIFS 根卷 |
| `recovery-ram-test.img` | 从内存启动测试 Recovery，只读检查 `data` 中暂存的升级包 |

## 安装与升级

1. **首刷**。先备份本机分区，使用 USB Burning Tool 加载 `CMCC-S1-recovery-install.img`。选择按分区写入，关闭全盘擦除，保留本机 `data`。安装会替换原厂 Recovery。写入项为 `_aml_dtb`、`boot`、`system` 和 `recovery`。[烧录清单](recovery/aml-burn.conf)
2. **确认启动**。正常上电后打开[系统页](http://192.168.78.1/#system)，检查版本、持久化存储和升级状态。Wi-Fi、配对和面板设置保存在 `data` 的 `cmcc-settings-v2` 目录。数据卷挂载失败时，设置暂存在 RAM。
3. **后续更新**。上传可信的 `CMCC-S1-web-upgrade.tar.gz`。校验型号和版本后确认安装，保持供电。系统将包暂存到 `data`，通过 `misc` 请求 U-Boot 启动 Recovery。Recovery 复验确认 ID、型号、镜像布局和 SHA-256，依次写入 `system` 的 `rootfs` 卷与 `boot`，读回校验成功后清除升级请求。

网页升级的写入范围是 `system` 和 `boot`。常规系统更新独立 Recovery 或 `_aml_dtb` 使用对应的 USB 安装包。BL301 调频实验涉及引导组件，相关代码位于 [bootloader/bl301](bootloader/bl301/) 和 [dvfs](dvfs/)。

## 开发镜像

完成原厂唤醒资源导入后，运行 `make -j2 BOARD=cmcc-s1 firmware` 可在 `out/cmcc-s1/images/` 生成 `boot-ram.img`、`boot.img`、`system.ubi` 和 `linux.dtb`。RAM 镜像包含内核、压缩的根文件系统和设备树，加载窗口为 `0x06000000` 至 `0x08ffffff`，总大小上限 48 MiB。[镜像生成脚本](make-images.py)

旧的 `make BOARD=cmcc-s1 upgrade` 同样需要 `STOCK_DIR` 和 `AML_PACKER`，生成 `CMCC-S1-buildroot-update.img`，只写 `boot`、`system` 和 `_aml_dtb`。需要网页升级的设备使用前面的 `recovery-upgrade` 流程。

## 音频、按键与灯环

- 扬声器以 48 kHz 播放。NTP8810 驱动在准备播放时写入原厂 50 条 EQ 系数，十段用户 EQ 在 PCM 层处理。选择「原厂」会让用户层直通。蓝牙串口配置为 2 Mbaud、RTS/CTS。[内核构建脚本](linux/build.sh)
- `#sound` 的主音量为 0–100，触摸音量键按 12 档调节，橘色灯珠数量对应档位。短按电话键唤醒，长按 6 秒配网。长按播放／暂停键 3.5 秒切换蓝牙。短按麦克风键切换静音。S1 单键不允许恢复出厂设置。约定仅播放／暂停与麦克风静音两键同时持续按住至少 8 秒才可清空。当前单路 ADC 尚未验证能区分组合键，[.25](../../docs/s1-rust/voice-25.md) 暂停按键恢复出厂。[按键定义](../../app/webui/speaker_keys.go) · [提示音来源](rootfs-overlay/usr/share/cmcc-s1/sounds/sources.json)
- 麦克风以 16 kHz 采集，播放参考来自 TDM-C 回采。`#voice` 的房间扫频用于测量声学响应，方向校准用于绑定四个拾音孔。按上、右、下、左逐一测量，播放／暂停一侧为 0°。结果存入 `acoustics.json`。[声学处理](../../app/webui/internal/acoustics/)

### 支持 1488 MHz 引导的首刷包

先生成同版 `release`，再运行下列命令。`STOCK_DIR`、`AML_PACKER` 同上，`S1_TPL_BACKUP` 指向已验证硬件版本的完整 8 MiB 逻辑 TPL 备份。

```sh
python3 boards/cmcc-s1/dvfs/check-tpl.py "$S1_TPL_BACKUP"
make BOARD=cmcc-s1 first-install-from-release STOCK_DIR="$STOCK_DIR" AML_PACKER="$AML_PACKER" S1_TPL_BACKUP="$S1_TPL_BACKUP"
```

`first-install/<版本>/CMCC-S1-First-Install-1488.img` 比常规首刷额外写 `tpl`。BL301 提供最高 1488 MHz，`S37cmcc-s1-diagnostics` 将正常系统的 `scaling_max_freq` 限制到 1200000 kHz。这个限制在系统启动过程中生效。`CMCC-S1-TPL-1200-rollback.img` 只恢复匹配版本的 1200 MHz TPL。两份镜像均只适用于已验证的 BL2、FIP 和分区表组合。已发现另一版原厂 BL33，核对不符时请停止。已有系统通过普通 Web 更新不会改写 TPL。

## S1 机内迁移开发包

```sh
# 从头构建普通固件和专用过渡包
make BOARD=cmcc-s1 migration
# 已保留同版 release、Recovery 及对应 Buildroot 构建卷时可仅执行此目标
make BOARD=cmcc-s1 migration-from-release
```

产物在 `out/cmcc-s1/transition/<版本>/migration-r2/`。旧密钥仅由主机侧 `cmcc-transition` 读取。打包程序检查原有 release、内核和 Buildroot 卷的 UBIFS 摘要，在独立临时目录重建过渡根文件系统，不将升级工具或内置 Recovery 写回常规 Buildroot 目标目录。`migration-from-release` 不覆盖常规包、首版机内迁移包或原有 USB 过渡包。

仅针对已安装 `2026.12.2-dev-migration` 的设备，`make BOARD=cmcc-s1 migration-bootfix` 从 `out/cmcc-s1/transition/2026.12.2-dev/migration/` 读取并校验首版成品，按原包的启动镜像和 Recovery 参数生成独立 SSH 修复脚本，输出到同级 `migration-bootfix/`。此目标不需要签名密钥。操作见[迁移指南](../../docs/s1-migration.md)。

有些 U-Boot 会使用独立设备树。仅过渡内核编入 [S1 分区检查](migration/recovery-window.h)，在注册分区时检查机型、NAND 几何、启动参数、旧标签或可恢复的中断状态。内核只读取闪存。新 Recovery 全分区匹配时按设备树保持只读。[机内工具](../../app/webui/cmd/cmcc-s1-migrate/)负责备份、再次核对、擦写和回读。详见[操作指南](../../docs/s1-migration.md)。

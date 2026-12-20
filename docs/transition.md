# 从旧项目固件过渡到 CMCC Speaker OS

适用于已经运行本项目旧签名固件、网页能正常升级的设备。**不是原厂系统的通刷包。** 原厂机、没有配套 Recovery 的早期 S1、没有 A/B 引导的 SL1，或无法取得匹配过渡包的设备，请按[各板首刷指南](../README.md#选择设备)处理。不要重命名其他机型的镜像尝试安装。

## CMCC-S1 专用过渡包

S1 旧签名版可以选择[机内更新 Recovery 的专用过渡包](s1-migration.md)。本开发版需要真机验证。旧网页接收 `CMCC-S1-<版本>-migration-r2.tar.gz` 后，在过渡系统通过网页或 SSH 明确确认更新。使用该包时跳过下文的 USB 步骤。原有 `*-from-legacy.tar.gz` 方案继续保留。

## 先判断需要哪个文件

| 当前状态 | 操作 |
| --- | --- |
| 旧项目 Web 和旧签名校验器 | 在旧网页选择本机的 `*-from-legacy.tar.gz`，保持供电。旧网页只接受原先信任的签名。 |
| 过渡后已从 NAND 启动，新版 Web 提示缺少配套 Recovery | S1、MINI S1I 分别执行下文的 USB 步骤。仅在确认设备确实是旧 Recovery 且数据卷正常时操作。 |
| 新版系统已显示可安装，或刚用新版完整首刷包安装 | 直接用 `release/<版本>/` 下的普通包，不再使用过渡包。 |

升级前请核对机型、固件来源和同目录 `SHA256SUMS`，确认有本机备份和恢复手段。建议用 Micro-USB 管理，迁移后旧 Wi-Fi 地址将失效。若系统页显示临时存储、无法确认当前分区或处于未完成升级状态，请先停止并[导出诊断](diagnostics.md)。

## 第一步：旧网页安装过渡包

在「系统 → 固件升级」选择下表的文件，校验后核对版本，确认安装并等待重启。过渡包只换了旧版能读的清单和签名，系统和启动镜像与同批普通包完全相同。

| 型号 | 过渡包 | 操作要点 |
| --- | --- | --- |
| CMCC-SL1 | `cmcc-sl1-from-legacy.tar.gz` | 旧格式 `cmcc-sl1-ab-v1`。浏览器上传两次，写非活动槽。首次 B → A 可能覆盖 A 槽原厂系统。等待试启动健康确认，核对版本和实际槽位。成功后不需要第二步。 |
| CMCC-S1 | `cmcc-s1-from-legacy.tar.gz` | 旧格式 `cmcc-s1-sysupgrade-v2`。`data` 需有足够暂存空间。旧 Recovery 写入 `system` 与 `boot`。 |
| CMCC-MINI S1I | `cmcc-mini-s1i-from-legacy.tar.gz` | 旧格式 `cmcc-mini-s1-recovery-v1`，旧界面显示 `MINI-S1` 是正常的。若提示 USB 恢复，请在重启后打开 [USB 恢复页](http://192.168.78.1/) 并重新上传**同一个过渡包**，不是普通包。上限 48 MiB。 |

旧系统拒绝签名时不要重试其他型号，也不要生成新密钥来代替旧密钥。**没确认新系统已能正常启动前不要替换原 Recovery**，否则旧系统可能失去原有恢复通道。SL1 若退回旧槽，先排查健康确认失败的原因。

## 第二步：S1 和 MINI S1I 各更新一次 Recovery

正常系统把独立的 `recovery` 分区设为只读。过渡包安装后可以启动新系统，但旧 Recovery 仍要求旧签名。新版 Web 检测到恢复协议不匹配时会阻止安装普通包。两种 USB 工具均为开发阶段产物，需在有恢复条件的测试机上验证。

- **S1**：使用 `usb/CMCC-S1-recovery-only.img` 和该板的 Amlogic USB Burning Tool。必须关闭全盘擦除、擦除引导和重分区；如果工具不允许保留其他分区，请取消。检查烧录清单只有 `recovery`。不要选择 `CMCC-S1-recovery-install.img`，那是完整首刷镜像。USB 工具不能替你核对机内系统版本。
- **MINI S1I**：使用同一批次的 `usb/CMCC-MINI-S1I-Recovery-Only.zip` 或 `usb/CMCC-MINI-S1I-Recovery-Only-Windows.zip`，按[专用工具说明](../boards/mini-s1/installer/Recovery.md)进入 BootROM。完成五项备份后仅输入 `RECOVERY`。工具将机内 `kernel` 和 `system` 与 ZIP 中的普通包逐项比对，只有一致才更新 `recovery` 并读回。失败不会自动切换到整机安装。不要混用同版本号的不同构建批次。

按正常接法重新上电，用 USB 查看系统页。`/api/firmware-status` 应显示 `bootMode=nand`、`settingsPersistent=true` 和 `upgrade.installReady=true`。仍未就绪时先检查数据卷、分区、Recovery 和启动请求，不要反复刷写。以后按[普通包流程](整合方案.md#升级校验)更新。

2026 年 12 月 16 日，CMCC-S1 测试机完成了旧签名版迁移和新版普通包安装。[真机测试记录](s1-transition-20261216.md)列出了验证范围和启动时发现的问题。本次用串口和 USB 启动临时 RAM 环境更新 Recovery，Amlogic USB Burning Tool 的操作流程仍待单独验证。

## 第一次配置

三板统一使用数据卷内的 `cmcc-settings-v2`，绑定到 `/run/cmcc-config`。首次切换不导入旧 Wi-Fi、管理密码、SSH 授权、蓝牙绑定、投播名称、NAS、在线电台、HA 或声学校准设置。重新配网，手机端先忽略旧配对再配对，重新设置管理权限、SSH 和各项服务。新版本间正常升级和重启保留这批新设置。

这是配置隔离，不是对 NAND 的安全擦除。旧目录保留供旧槽回退，新版不读取；旧的恢复出厂标记也不复用。新版恢复出厂只清除新设置目录。不要格式化整个数据卷，或删除本机 MAC、校准数据、USB 身份、NV、引导和升级事务。S1 的 `misc` 和 MINI 的 `nv` 仍按原流程更新必要的启动请求字段。

## 维护者构建

普通 `make BOARD=… release` 和 `make release-all` 不生成、不读取升级密钥。只有生成旧版过渡包时，主机上的 [cmcc-transition](../app/webui/cmd/cmcc-transition/) 需要原旧系统匹配的 Ed25519 密钥对 `public`、`private`。使用旧缓存目录 `.cache/cmcc-{s1,sl1,mini-s1}-upgrade-key/`，或用 `LEGACY_KEY_DIR` 对单板指定其他目录。请将私钥放在构建挂载目录之外，不要分发。工具检查密钥对是否匹配，无法替你判断某台机器当年信任的是哪把钥匙。

```sh
# 一次构建普通包和对应过渡包；也可逐板 make BOARD=cmcc-s1 transition
make transition-all
# 已有本次 release 时直接重新封装，不重新编译镜像
make BOARD=cmcc-sl1 transition-from-release

# 两台单系统机型另做 USB 配套工具；须与上面使用相同版本和 PROFILE
make BOARD=cmcc-s1 transition-recovery \
  STOCK_DIR=/path/to/stock-boot-components AML_PACKER=/path/to/aml_image_v2_packer_new
make BOARD=cmcc-mini-s1i transition-recovery \
  MINIS1_STOCK_UBOOT=/path/to/mtdblock0_uboot.img

# 若保留了旧签名版的 SL1 ROOTFS2.ubi，在模拟 NAND 上测试旧 Web 接收过渡包
make BOARD=cmcc-sl1 verify-transition LEGACY_ROOTFS=/path/to/legacy/ROOTFS2.ubi
```

默认开发版路径为 `out/<BOARD>/transition/<版本>/`，USB 产物在同目录的 `usb/`。`PROFILE=stable` 使用 `out/stable/`，与开发版隔离。请在对应目录执行 `shasum -a 256 -c SHA256SUMS`。分发只选相应的过渡包、USB 成品和摘要，不要把工作目录、原机备份或密钥打进压缩包。

## 离线检查升级页面

在已安装 Node.js、`playwright` 和配套 Chromium 的开发机上，从仓库根目录执行 `node --test tools/test-upgrade-ui.cjs`。测试用模拟接口加载三款设备的实际管理页，检查旧 Recovery 拦截、选包、来源确认、SL1 备用槽提示和 MINI 大包提示，并验证取消后没有发出安装请求。测试只覆盖页面交互，运行时不连接音箱。固件构建不需要安装这些测试依赖。

## 生成整套开发版交付文件

先 `make release-all`。在主机环境中指定 `STOCK_DIR`、`AML_PACKER`、`S1_TPL_BACKUP`、`SL1_INSTALLER` 和 `MINIS1_STOCK_UBOOT`，按以下顺序运行。旧系统过渡及 SL1 独立工具的 v4 外层使用已有密钥。普通 Web 包完全独立。

```sh
make BOARD=cmcc-s1 transition-from-release transition-recovery first-install-from-release
make BOARD=cmcc-sl1 transition-from-release
make BOARD=cmcc-sl1 first-install-from-release
make BOARD=cmcc-mini-s1i first-install-tool first-install-tool-windows
python3 tools/collect-release.py --burn-tool "$AML_BURN_TOOL_ZIP"
```

SL1 的独立工程默认位于 `../CMCC-SL1-Installer`。从已经验签的 v4 基础包复用冷启动引导和读取器，用本次的 BOOTIMG2、ROOTFS2 重建。打包程序复核静态 UBI 卷中的完整 SquashFS。首装需要同机备份，使用各平台程序的备份、首装菜单。`AML_BURN_TOOL_ZIP` 是本地的 `Aml_Burn_Tool.zip`，仅用于整理本地工具目录，外部分发前请确认许可。

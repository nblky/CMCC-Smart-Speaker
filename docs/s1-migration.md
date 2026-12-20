# CMCC-S1 旧签名版迁移指南

**开发测试包，尚未在真机完成全流程验证。** 适用于已运行本项目 S1 旧签名版、原网页可以安装 v2 包、有配套旧 Recovery 的设备。请在具备串口或 USB 救援条件的测试机上验证。已使用 v3 升级的设备无需迁移。原厂系统、SL1、MINI S1I 以及已经安装传统过渡包的新系统都不适用。

## 已经启动首版过渡系统，网页提示 boot 坏块

`2026.12.2-dev-migration` 首版误把整个 `boot` 分区都当作启动镜像。有坏块时，网页可能显示 `unexpected boot NAND offset, type or bad blocks`。例如物理块 378 在 `boot` 内偏移 11.25 MiB，超出本批 4,556,800 字节的启动镜像。请保留坏块标记，**不要在过渡系统再次上传 v2 包**。

1. 在音箱安全设置中配置 SSH 公钥并启用 SSH。电脑进入 `out/cmcc-s1/transition/2026.12.2-dev/migration-bootfix/`，核对摘要并运行检查。默认通过 USB 连接 `192.168.78.1`。使用局域网时需已允许该网络的 SSH，并在 `check` 或 `apply` 后加上设备 IP。

   ```sh
   shasum -a 256 -c SHA256SUMS
   sh CMCC-S1-2026.12.2-dev-migration-bootfix.sh check
   ```

2. 仅当输出 `pending` 时运行下面的命令。脚本会再次检查，备份原工具到 `/usr/sbin/cmcc-s1-migrate.pre-bootfix`，然后原子替换 `/usr/sbin/cmcc-s1-migrate`。脚本按工具实际大小检查系统卷的可用空间，系统卷只读时会停止。脚本不会写 Recovery 或重启。

   ```sh
   sh CMCC-S1-2026.12.2-dev-migration-bootfix.sh apply
   ```

3. 看到 `Migration tool repaired` 后刷新系统页，从下方第 4 步继续。版本号仍为 `2026.12.2-dev-migration`。如检查失败，保留终端输出和诊断报告，停止操作。`-migration-r2` 已包含修复，无需运行此脚本。

## 从旧签名版通过网页完成

1. 备份本机资料，保持供电。核对同目录的 `SHA256SUMS`。旧系统的 `data` 可用空间需达到包大小加 4 MiB，`2026.12.2-dev-migration-r2` 这批至少预留 77 MiB。
2. 在旧网页「系统 → 固件升级」上传 `CMCC-S1-<版本>-migration-r2.tar.gz` 原文件。校验通过后确认安装。旧 Recovery 写入 `system` 和 `boot`，随后启动过渡系统。旧签名不匹配时停止。
3. 新系统不导入旧 Wi-Fi、管理密码、SSH 公钥和蓝牙配对。重新配置网络，用管理密码登录，或从 USB 管理网口访问 `http://192.168.78.1/#system`。检查版本带 `-migration`，从 NAND 启动，持久设置可用。首次备份需至少 20 MiB 可用数据空间。
4. 在「系统 → 固件升级」点击「备份并更新 Recovery」并确认。工具按旧版安装器的规则跳过 `boot` 坏块，检查可用容量、实际镜像长度和 SHA-256。`misc` 和 `recovery` 仍须零坏块。工具备份旧 Recovery、写入内置镜像、回读整个 16 MiB 分区并核对 SHA-256。成功后设备会重启。此步骤不需要额外上传文件，不写入 `boot`、`misc`、`system`、`_aml_dtb`、TPL 或引导区。
5. 再次打开系统页，确认「Recovery 校验通过，已恢复只读保护」。`/api/firmware-status` 应显示 `upgrade.recoveryMigration=ready` 和 `upgrade.installReady=true`。此时可以安装正常的 `CMCC-S1-web-upgrade.tar.gz`。再次升级前仍运行过渡内核。安装普通包会换回常规内核并移除过渡工具，保留新配置。

## 通过 SSH 完成第 4 步

在过渡系统的安全设置中配置 SSH 公钥并启用 SSH。以 root 登录后执行只读检查。

```sh
cmcc-s1-migrate check
```

仅当输出 `pending`、已确认设备和备份条件时才执行下一条。网页和 SSH 任选一个入口。

```sh
cmcc-s1-migrate install --confirm
```

输出 `reboot` 时执行 `reboot`。重新登录后再运行 `cmcc-s1-migrate check`，预期输出 `ready`。看到 `ready` 就无需再写。检查或写入报错时停止，保留错误和诊断报告，避免反复擦写。

## 异常处理

- 旧分区逻辑备份位于 `/run/cmcc-s1-data/cmcc-recovery-backup/legacy-<完整 SHA-256>.bin`，持久保存在 `data` 中。首次备份通过检查后才允许擦除。请保留备份和同目录事务记录，不要格式化数据卷。
- 浏览器断开时，先重新连接并刷新状态。若设备中途断电后仍能启动过渡系统，先用 `check` 检查。仅支持有匹配备份和事务记录、且分区符合可识别擦除或写入进度的重试。无法读取、坏块、校验不符等情况可能需要 USB 救援。请勿尝试对固定 MTD 编号手工写入。
- `cmcc-s1-from-legacy.tar.gz` 是另一个需要单独更新 Recovery 的过渡包。已经刷了该包且系统提示缺少配套 Recovery 时，请沿用原来的救援流程。新版网页会拒绝 v2 签名包。
- 迁移不改变引导频率表。普通 v3 包依旧只检查兼容性和完整性，请只安装可信来源的固件。

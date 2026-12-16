# CMCC-MINI S1I 过渡：只更新 Recovery

仅适用于已经通过旧网页成功安装同一批 `cmcc-mini-s1i-from-legacy.tar.gz`、且能从 NAND 正常启动的设备。原厂机请使用首刷工具。先核对下载来源和 ZIP 的 SHA-256，保留早先的原厂备份。

1. 完整解压，连接一台设备。在 macOS 上准备 Python 3.9+ 和 libusb，双击 `刷机.command`；Windows 11 x64/ARM64 双击 `Flash.cmd`。也可先加 `--check` 只检查设备。
2. 按提示完全断电，使用已验证的 Micro-USB ID 接 GND 接法上电，进入 BootROM。Windows 若缺少驱动，仅为 `A108:C309` 安装 WinUSB。RAM 安装环境启动后会切换到 USB NCM，电脑应取得 `192.168.78.2`。
3. 等待五项备份和 SHA-256 检查完成。只应看到「只更新 Recovery」和 `RECOVERY` 确认词；若要求 `FLASH` 请取消。输入 `RECOVERY` 后保持供电，工具会检查机内 kernel 和 system 是否与过渡包一致，不符即停止，不会转入首刷。ZIP 内的 `firmware.tar.gz` 用于比对，不会在此模式写入系统。
4. 等待写入和回读成功。断电、解除短接后正常上电，在系统页检查网页升级就绪。可运行 `python3 flash.py --verify-boot` 或 `Flash.cmd --verify-boot`。若中途失去连接，保持供电并用 `--install-status` 检查状态，切勿直接断电。

过渡后重新配网、配对并设置管理权限。以后使用同型号普通包，不需要再次运行此工具。

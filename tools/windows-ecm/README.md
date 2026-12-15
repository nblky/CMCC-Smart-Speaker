# CMCC Windows ECM 用户态驱动 · 测试版

适用于 Windows x64、ARM64 和管理地址为 `192.168.78.1` 的 CMCC-S1、MINI-S1 旧版 ECM 固件。Windows 11 上已显示 `UsbNcm Host Device` 的音箱直接使用系统网卡。SL1 的管理地址是 `192.168.77.1`。

## 连接

1. 将 ZIP 完整解压到本机，使用 Micro-USB 数据线连接一台音箱。等音箱正常启动。
2. 右键 `Start.cmd` 选择「以管理员身份运行」。首次运行会尝试给匹配的 CDC ECM 接口绑定 Windows 自带的 WinUSB，登记访问接口并重启该接口。Windows 提示重新插拔时，插回原端口后再运行一次。
3. 窗口显示「USB 网卡 192.168.78.2/30 已就绪」后，打开 `http://192.168.78.1/`。首次通过 USB 收到音箱 80 端口返回的数据时，窗口会显示「已收到音箱 192.168.78.1 的 Web 响应」。保持窗口打开，结束时按 `Ctrl+C`。下次使用时重新运行 `Start.cmd`。

程序通过 WinUSB 操作 ECM，使用 Wintun 创建临时网卡 `CMCC Speaker ECM`，地址固定为 `192.168.78.2/30`，仅转发本机与音箱之间的 IPv4 数据。WinUSB 绑定和接口 GUID 会保留。关闭程序会释放临时网卡。程序本身为未签名测试版，随附的 Wintun DLL 取自官方签名发行包。

## 首次绑定

自动绑定失败时，在设备管理器中找到带黄色感叹号的 `CDC ECM`，属性 → 详细信息中核对硬件 ID `USB\VID_1D6B&PID_0104&MI_00`、兼容 ID `USB\Class_02&SubClass_06`，以及父设备产品名 `CMCC-S1` 或 `MINI-S1`。SL1 的串口使用相同的硬件 ID，需同时核对这几项。

对该 ECM 接口选择「更新驱动程序 → 浏览我的电脑以查找驱动程序 → 让我从计算机上的可用驱动程序列表中选取 → 通用串行总线设备 → WinUsb Device」。完成后再运行 `Start.cmd` 登记接口 GUID。需要撤销绑定时，在设备管理器中对这条 WinUSB 接口执行「卸载设备」，再拔插音箱。

若出现「ECM 数据接口未与控制接口组合」，请记录设备管理器中同一 USB 父设备下各接口的硬件 ID 和兼容 ID。本版要求 Windows 将 ECM 控制接口 0 和数据接口 1 组合成同一个 USB 功能。若网卡就绪后浏览器仍打不开管理页，可检查音箱 Web 服务及电脑上与 `192.168.78.0/30` 冲突的网段。

## 固件与构建

USB 协议由音箱固件在绑定 USB 控制器之前选定。MINI-S1 的 Windows 首刷环境和配套 Recovery 选择 NCM，旧版常规系统选择 ECM。Linux 主机可用 `cdc_ncm` 和 `cdc_ether`。macOS 主机使用系统 NCM 和 ECM 驱动。Windows 工具仅处理已枚举的 ECM 接口。

在仓库根目录执行 `sh tools/windows-ecm/build.sh`，需要 Go 1.25 或更高版本、curl、shasum、zip 和 unzip。输出位于 `out/windows-ecm/CMCC-Windows-ECM.zip`。

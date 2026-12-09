# CMCC SL1 设备管理页

默认首页使用 lidar-mainline 的完整 Web UI。上游提交为 `b4632ac02a9efc5a4104a2ab6a8ace1bf483d90e`。本仓库的 `lidar/index.html` 和 `lidar/api.cgi` 是该提交 `tools/webui/` 的完整原件。前者内含上游全部视图、图标、样式和交互脚本，后者供对照 Echo 的服务协议。设备端由 Go 服务执行 SL1 的操作，`assets/lidar-sl1.js` 将上游视图接到面板、BlueZ、Wi-Fi 和系统诊断。中文翻译目前覆盖导航、蓝牙和部分常用控件，其余文案回退到上游英文。旧 SL1 面板入口为 `/sl1`。[上游源文件](https://github.com/LeagueRaINi/lidar-mainline/tree/b4632ac02a9efc5a4104a2ab6a8ace1bf483d90e/tools/webui)

## 连接

USB 组合设备同时提供 CDC NCM 和 ACM。音箱的 USB 地址为 `192.168.77.1/30`。USB 上的 DHCP 只发放 `192.168.77.2` 和子网掩码。原有局域网也可通过 DHCP 分配给 `wlan0` 的 IPv4 地址访问。12 月 6 日候选版首次打开管理页即可配置。安全页支持设置 PIN、密码和登录范围。通过 USB 或音箱热点配置家庭 WPA2 网络，关联和 DHCP 成功后配置保存在本机 USRDATA。旧恢复包仍使用打包时的 PIN。

12 月 6 日的轻量 AirPlay 候选版增加了开放配网热点。首次启动没有 Wi-Fi 配置，或开机尝试已保存网络未取得 IPv4 地址时，设备尝试广播 `XiaoYan-XXXX`（无线 MAC 后四位大写）。手机连热点后打开 `http://192.168.76.1/`，进入管理页的 Wi-Fi 标签。USB 管理地址为 `http://192.168.77.1/#wifi`。两处共用登录设置和配网接口。提交后热点暂时断开，连接失败会重新开放。

## 构建

在 Mac 或 Linux 主机执行 `firmware/webui/build.sh /绝对路径/overlay`。需要 Go 和 Docker。可通过 `SL1_BUSYBOX_EXTRAS` 指定 ARM64 Alpine 的 busybox-extras 文件，构建器使用其中的 udhcpd。旧的实验内核未启用 EVENTFD，在这份内核运行时使用 `GOTOOLCHAIN=go1.22.12` 构建。新的 gen2 内核构建配置已启用 EVENTFD 和 USB_CONFIGFS_NCM。

构建根文件系统时，给 `firmware/build-rootfs.sh` 传入 `SL1_WEB_OVERLAY` 和用当前 `firmware/voice/build.py` 生成的 `SL1_VOICE_OVERLAY`。两个变量均为根目录，下一层为 `opt`。无线管理工具通过 `SL1_WIFI_TOOLS` 和 `SL1_BLUEZ_TOOLS` 指定已验证的 ARM64 用户态归档。板级内核、设备树、射频固件和模块使用 SL1 gen2 构建流程。

`SL1_BT_NAME_FILE` 可指定本机原厂蓝牙名称文本。系统也能读取已挂载的 `/data/misc/bluetooth_name.txt`。候选版的网页登录设置与 Wi-Fi 配置保存在 USRDATA 的 cmcc-sl1-settings 目录。网页登录会话和临时曲库位于 RAM。声学资源由设备所有者的本地固件备份提供。

## 当前范围

音乐库上限为 16 MiB。主界面将曲目转为 44.1 kHz 双声道。播放、暂停、定位、切曲、媒体静音和实体键使用同一个面板。设备媒体音量为 0–100，0 静音，50 对应 −20 dB，100 对应 0 dB。手机和音量键使用 15 个有声档。开机和休眠提示使用独立音量。

蓝牙页通过 BlueZ 显示已配对设备和实时连接状态，支持配对确认、忘记设备和改名。SL1 的 RAM 实测已播放 SBC 和 AAC（44.1 kHz 双声道）。启用 AVRCP 的 BlueZ 5.88、BlueALSA 4.3.1 和面板进程共同处理媒体音量。手机重新配对后确认双向同步。BTIF 轮询为 150 µs。面板统一管理媒体音量。媒体使用原厂 44.1 kHz 的左右声道 PEQ。声音页按频率从低到高显示六个竖向推子，各频点的绝对增益范围为 −20 至 +20 dB，步进 0.5 dB。原厂第 3、8 槽直通。原厂和自定义曲线可切换，总开关控制播放 EQ 旁路。

无线网络页显示 wlan0 的 IPv4、IPv6 前缀和链路速率。Wi-Fi 开关控制 WLAN 的 rfkill，USB 上能管理保存的无线配置。首次访问默认深色，浏览器已保存的主题优先。

原版智能家居、语音、系统更新、存储和设置向导视图均随主界面提供。Zigbee、Thread、Echo 的 Fire OS 导入及 OTA 流程需要相应的板端实现。SL1 当前的麦克风静音、待机 RGB、登录范围和面板 JSON 备份由本机服务处理。

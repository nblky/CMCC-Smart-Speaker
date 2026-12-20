# RK3588S 上的 Matcha 中文语音合成

[音箱](../../docs/home-assistant.md)采音和播放，Home Assistant 负责对话。HA 将回复文本通过 Wyoming 交给板卡的 `10200/tcp`，收到 16 kHz 单声道 16 位 PCM。可与板上的 [Qwen3-ASR](../wyoming-qwen3-asr/README.md) 同时使用，后者监听 `10300/tcp`。合成时不调用云服务。

## 接入与回切

1. 在 HA「设置 → 设备与服务 → Wyoming Protocol」中添加服务，输入板卡 IPv4 地址和端口 `10200`。如首次使用 Wyoming，请从「添加集成」进入。已添加的服务无需重复配置。
2. 在「设置 → 语音助手」打开分配给目标音箱的中文助手，保留对话代理和语音转文字设置。把文字转语音设为 **Matcha-TTS RK3588S**，语言选中文（中国），声音选 **Matcha 普通话 v2**，保存更新。不要修改其他助手的配置。
3. 在该助手菜单中打开「调试」查看最近一次语音交互。发出“现在几点了”后，应能看到语音识别、对话和语音合成均完成。合成引擎对应的音色标识是 `matcha-zh-v2`。HA 可缓存回复，实际合成耗时以板端日志为准。音箱的音量、网络和播放延迟需单独检查。
4. 如需回切，先把该助手的文字转语音改回之前的服务（例如 Google Translate），或把音箱主助手改回原助手。确认没有其他客户端使用后，可在板上执行 `systemctl disable --now wyoming-matcha-tts`。

## 从初版升级

更新板端代码并重启服务。在 HA「设置 → 设备与服务 → Wyoming Protocol」找到 Matcha-TTS RK3588S，选择「重新加载」。打开目标助手，确认声音为「Matcha 普通话 v2」并更新。新标识让 HA 为同一句回复生成新音频，无需清空其他助手的缓存。服务仍接受旧的 `matcha-zh` 请求。

v2 保留原模型，固定解码器的初始噪声，启动时用同一音色合成「已关闭」和「百分之」并保存在内存中。对于句末的「已关闭」，先合成设备名，再接上状态。对于百分比，先合成数值，再与固定前缀拼接，前后各保留约 25 毫秒的静音。这两处可能有轻微停顿。其他句子仍由模型直接合成。

## 板端部署

实测环境为 Armbian Bookworm、Python 3.11、RKNPU 0.9.8 和 RKNN Runtime 2.3.2。需要 systemd、python3-venv、git、curl、libgomp1、可用的 NPU 及 `/usr/lib/librknnrt.so`。系统应已设置 `render` 和 `video` 设备组。将本目录复制到板端 `/opt/wyoming-matcha-tts`，按实际环境替换下列示例 IP，以 root 执行。

```sh
cd /opt/wyoming-matcha-tts
bash prepare.sh
printf 'TTS_HOST=192.168.1.75\nHA_HOST=192.168.1.190\n' >/etc/default/wyoming-matcha-tts
install -m 0644 wyoming-matcha-tts.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now wyoming-matcha-tts
```

`prepare.sh` 安装独立虚拟环境，按 `models.lst` 的固定修订下载并校验模型、词典等文件。服务以 `wyoming-tts` 用户运行，初始化时生成一次短语音预热。更新代码或 IP 后执行 `systemctl restart wyoming-matcha-tts`，等日志出现 `Wyoming TTS ready`。静态 RKNN 模型在 2.3.2 上查询动态形状时会输出警告，可用下方合成测试确认实际运行状态。

Wyoming 使用明文 TCP。服务绑定板卡局域网地址，只处理来自 HA 和板卡自身 IP 的请求。请给两台设备保留固定地址，避免公网转发。板端正常服务日志记录来源、字数和耗时，无需保存原文或音频。HA 调试记录和缓存由 HA 管理。

## 测试和诊断

```sh
cd /opt/wyoming-matcha-tts
. /etc/default/wyoming-matcha-tts
systemctl is-active wyoming-matcha-tts
journalctl -u wyoming-matcha-tts --no-pager -n 25
venv/bin/python -B -m unittest -v
venv/bin/python -B check.py "$TTS_HOST" '现在是下午3:08，温度是23.5度。' --wav /tmp/matcha-test.wav
venv/bin/python -B check.py "$TTS_HOST" '客餐厅风扇灯已关闭' --wav /tmp/matcha-close.wav
venv/bin/python -B check.py "$TTS_HOST" '湿度是60%。' --wav /tmp/matcha-humidity.wav
```

`check.py` 测试服务发现、合成、音频格式和结束事件。它只在传入 `--wav` 时写文件，不触发播放。若同一板卡已部署 Qwen3-ASR，可把生成的文件直接交给识别服务回听，避免触发 HA 控制动作。

```sh
venv/bin/python -B /opt/wyoming-qwen3-asr/check.py "$TTS_HOST" /tmp/matcha-test.wav
```

## 模型与边界

- [Matcha](https://huggingface.co/ruisv/rcdl-matcha-tts) 编码器、解码器和 [Vocos](https://huggingface.co/ruisv/rcdl-vocos) 声码器使用 RK3588 FP16 RKNN 模型。实现参考 [RCDL 的语音合成](https://github.com/ruisv/rcdl/blob/97e2a34d1d930874f249fdf7f0dee0cbbcc0cb4a/src/tasks/tts.cc)及[声码器](https://github.com/ruisv/rcdl/blob/97e2a34d1d930874f249fdf7f0dee0cbbcc0cb4a/src/tasks/vocoder.cc)。词典处理、时长展开、逆短时傅里叶变换和音量调整由 CPU 完成。模型和运行库遵循各自许可。
- 本配置提供一个普通话音色。对常见时间、年份、温度和百分比做中文读法转换，按词典最长匹配发音。拉丁字母逐个近似拼读，词典外字符可能跳过。人名、多音字和复杂单位需要按场景试听。
- 每次接收完整文本，最多 1000 个字符，按句合成并分块返回音频。单个工作线程串行访问 NPU，同时最多接受 4 个合成请求。单连接超时 60 秒。超长播报建议由调用方分段。

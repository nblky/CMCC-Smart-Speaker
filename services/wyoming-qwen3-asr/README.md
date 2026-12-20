# RK3588S 上的 Qwen3-ASR 中文语音识别

[音箱](../../docs/home-assistant.md)用原有唤醒词和 ESPHome 上传语音。Home Assistant Assist 负责断句，经 Wyoming TCP 发送 16 kHz、单声道、16 位小端 PCM。板端在收到 `audio-stop` 后返回一条中文转写。每次最多 15 秒，超长请求报错，避免把截掉后半句的指令交给 HA。板端不需要麦克风，音箱无需安装 sherpa-onnx。

## 在 HA 中使用

1. 在「设置 → 设备与服务 → 添加集成 → Wyoming Protocol」添加板卡的 IPv4 地址和端口 `10300`。已有 Wyoming 时可在集成页选「添加服务」。
2. 在「设置 → 语音助手」新增中文助手，例如「和苗 Qwen3 中文」。对话代理选 Home Assistant，语音转文字选 Qwen3-ASR RK3588S，语言选中文（中国）。按原助手选择支持中文的文字转语音服务。使用 Google Translate 时，回复合成需要联网。
3. 在目标音箱的 ESPHome 设备页确认 Wi-Fi IP。将主 `Assistant` 改为新助手，`Speech Processing` 保持 Home Assistant。可保留第二助手及其他设备的配置。要回切，在主 `Assistant` 重新选择原助手即可。
4. 喊“和苗和苗”，听到提示音后说“现在几点了”。在新助手菜单进入「调试」，检查语音转文字输出、对话响应和文字转语音。若转写正确但出现 `no_intent_match`，排查 HA 的中文意图、公开实体或句子触发器。例如“明天天气怎么样”可能需要为天气预报单独配置句子和数据源。

识别服务只允许配置的 HA 和板卡自身的 IP 发送请求。Wyoming 使用明文 TCP，请放在可信局域网，避免公网转发。建议给两台主机保留 DHCP 地址。地址变化时同步修改板端配置并重启服务，板卡地址变化还需更新 HA 连接。服务日志记录耗时、音频长度、字数，不写语音文件或转写正文。HA 自身的调试历史由 HA 管理。

## 重新部署

已在 RK3588S、Armbian Bookworm、Python 3.11、RKNPU 0.9.8 上测试。依赖 systemd、python3-venv、git、curl、libgomp1 及可用的 NPU 设备。将本目录复制到板端 `/opt/wyoming-qwen3-asr`。在板端以 root 执行，替换下面两个示例 IP。准备脚本校验模型文件，缺少 `/usr/lib/librknnrt.so` 时安装 Rockchip 2.3.2。已有库时请确认与模型兼容。

```sh
cd /opt/wyoming-qwen3-asr
bash prepare.sh
printf 'ASR_HOST=192.168.1.75\nHA_HOST=192.168.1.190\n' >/etc/default/wyoming-qwen3-asr
install -m 0644 wyoming-qwen3-asr.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now wyoming-qwen3-asr.service
```

## 日常检查

```sh
cd /opt/wyoming-qwen3-asr
. /etc/default/wyoming-qwen3-asr
systemctl is-active wyoming-qwen3-asr
journalctl -u wyoming-qwen3-asr -n 25 --no-pager
venv/bin/python -B check.py "$ASR_HOST"
venv/bin/python -B check.py "$ASR_HOST" /path/to/16k-mono.wav
venv/bin/python -B -m unittest -v
```

`check.py` 只向识别服务提交音频，不触发 HA 操作。重启后等日志出现 `Wyoming STT ready` 再测试。模型常驻内存，单线程排队推理。要停用，先让使用此引擎的音箱回切，然后在板端执行 `systemctl disable --now wyoming-qwen3-asr`。

## 模型与兼容性

- [参考 WebSocket 项目](https://github.com/tonydaishui388-bot/rk3588-qwen3asr-streaming-websocket-python)在板端采音并推送结果。这里采用 HA 的 Wyoming STT 接口，无需打开 9443。
- [qzxyz/qwen3asr_rk](https://huggingface.co/qzxyz/qwen3asr_rk) 提供 Python 引擎、RKLLM 1.2.3、词表及嵌入表。其原始 RK3588 编码器实测输出 26 个音频 token，配套 FP16 解码器在本机单次调用只返回首个词。部署脚本改用下列权重。
- [erquren/Qwen3-ASR-0.6B-RK](https://huggingface.co/erquren/Qwen3-ASR-0.6B-RK) 提供 4 秒和 15 秒 FP16 编码器、三核 W8A8 解码器与 Mel 滤波器。按输入长度选择编码器，使用有效帧掩码。部分算子在 CPU 上执行。两个仓库的嵌入表校验值相同。
- `prepare.sh` 固定上游修订，`runtime.lst` 和 `models.lst` 保存校验值。调用了该版本引擎的内部模型表，升级时需复测音频长度边界和中文指令。模型和运行库遵循各自的许可证。

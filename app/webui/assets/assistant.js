// SPDX-License-Identifier: GPL-2.0-only
"use strict";

function initVoiceAssistantPage() {
  if (!$("view-voice") || $("view-assistant")) return;

  for (const [key, en, zh] of [
    ["nav.assistant", "Voice Assistant", "语音助手"],
    ["ai.lead", "Select cloud voice engines (Alibaba Bailian Qwen4, DeepSeek, or Lingxin), edit credentials, and inspect live streaming conversations.", "选择语音助手渠道（阿里云百炼 Qwen4、DeepSeek 或阿里云灵芯），配置密钥参数，查看实时状态、流式字幕与历史对话。"],
    ["ai.statusCard", "Live status & controls", "运行状态与控制"],
    ["ai.providerLabel", "Active channel", "当前渠道"],
    ["ai.phaseLabel", "State", "运行状态"],
    ["ai.pcmLabel", "AEC audio stream", "AEC 音频流"],
    ["ai.vadLabel", "Mic activity", "人声检测"],
    ["ai.wakeLabel", "Last wake word", "最近唤醒词"],
    ["ai.speakerLabel", "Current speaker", "当前说话人"],
    ["ai.turnsLabel", "Turns / Barge-ins", "对话轮次 / 打断"],
    ["ai.seqLabel", "Lingxin seq", "灵芯会话/轮次序号"],
    ["ai.startBtn", "Start listening", "开始聆听"],
    ["ai.stopBtn", "Interrupt / Stop", "立即打断 / 停止"],
    ["ai.clearBtn", "Clear history", "清空历史"],
    ["ai.configCard", "Channel & configuration", "渠道选择与配置"],
    ["ai.saveBtn", "Save configuration", "保存配置"],
    ["ai.saving", "Saving…", "保存中…"],
    ["ai.saved", "Voice assistant configuration saved", "语音助手配置已保存"],
    ["ai.sysPrompt", "System prompt", "系统提示词"],
    ["ai.timeout", "Continuous timeout (s)", "连续对话超时（秒）"],
    ["ai.maxHist", "Context turns", "上下文轮数"],
    ["ai.bargeEnable", "Enable semantic barge-in during playback", "播报期间启用语义打断"],
    ["ai.bargeSens", "VAD sensitivity", "打断灵敏度"],
    ["ai.backchannels", "Ignored backchannel words (comma-separated)", "附和词过滤（不触发打断，逗号分隔）"],
    ["ai.advanced", "Advanced endpoints", "高级接口地址"],
    ["ai.chatCard", "Live transcript & history", "实时状态与历史对话"],
    ["ai.noHistory", "No conversation history yet. Wake the speaker or send a text message below.", "暂无历史对话。使用唤醒词唤醒音箱，或直接在下方输入文字开始测试。"],
    ["ai.sendBtn", "Send", "发送"],
    ["ai.sendPh", "Type a message to test streaming LLM & TTS playback…", "输入文字测试流式对话与音箱播报…"],
    ["ai.phase.idle", "Idle", "待机中"],
    ["ai.phase.connecting", "Connecting", "连接中"],
    ["ai.phase.listening", "Listening", "聆听中"],
    ["ai.phase.thinking", "Thinking", "思考中"],
    ["ai.phase.speaking", "Speaking", "播报中"],
    ["ai.phase.error", "Error", "异常"],
    ["ai.interrupted", "Interrupted", "已打断"],
    ["ai.user", "User", "用户"],
    ["ai.assistant", "Assistant", "助手"],
  ]) {
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
  }

  const navLink = document.createElement("a");
  navLink.href = "#assistant";
  navLink.dataset.view = "assistant";
  navLink.innerHTML = '<svg class="i" aria-hidden="true"><use href="#i-chat"></use></svg><span data-i18n="nav.assistant">Voice Assistant</span>';
  const voiceNav = document.querySelector('#nav a[data-view="voice"]');
  if (voiceNav) voiceNav.after(navLink);
  VIEWS.push("assistant");
  ADMIN_VIEWS.push("assistant");

  const section = document.createElement("section");
  section.id = "view-assistant";
  section.hidden = true;
  section.innerHTML = `
    <div class="vh"><div><p class="eyebrow" data-i18n="nav.speaker">Speaker</p><h2 data-i18n="nav.assistant">Voice Assistant</h2><p class="lead" data-i18n="ai.lead"></p></div></div>
    <div class="cols">
      <div class="col">
        <div class="card">
          <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-bolt"></use></svg><span data-i18n="ai.statusCard"></span></h3><span class="pill" id="ai-phase-pill">–</span></div>
          <dl class="kv">
            <dt data-i18n="ai.providerLabel"></dt><dd id="ai-st-provider">–</dd>
            <dt data-i18n="ai.phaseLabel"></dt><dd id="ai-st-phase">–</dd>
            <dt data-i18n="ai.pcmLabel"></dt><dd id="ai-st-pcm">–</dd>
            <dt data-i18n="ai.vadLabel"></dt><dd id="ai-st-vad">–</dd>
            <dt data-i18n="ai.wakeLabel"></dt><dd id="ai-st-wake">–</dd>
            <dt data-i18n="ai.speakerLabel"></dt><dd id="ai-st-speaker">–</dd>
            <dt data-i18n="ai.turnsLabel"></dt><dd id="ai-st-turns">0 / 0</dd>
            <dt data-i18n="ai.seqLabel" id="ai-seq-dt" hidden></dt><dd id="ai-st-seq" hidden>–</dd>
          </dl>
          <p class="ai-err" id="ai-st-err" hidden></p>
          <div class="bar">
            <button type="button" class="pri" id="ai-btn-start" data-i18n="ai.startBtn"></button>
            <button type="button" class="ghost danger" id="ai-btn-stop" data-i18n="ai.stopBtn"></button>
            <button type="button" class="ghost" id="ai-btn-clear" data-i18n="ai.clearBtn"></button>
          </div>
        </div>
        <div class="card" id="ai-cfg-card">
          <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-sliders"></use></svg><span data-i18n="ai.configCard"></span></h3></div>
          <div class="ai-field">
            <label for="ai-provider" data-i18n="ai.providerLabel"></label>
            <select id="ai-provider">
              <option value="ha">Home Assistant (ESPHome 本地集成)</option>
              <option value="bailian">阿里云百炼 (Qwen4 流式对话 + CosyVoice)</option>
              <option value="deepseek">DeepSeek 官方 API (流式对话 + 流式 TTS)</option>
              <option value="lingxin">阿里云灵芯平台 (全双工 WebSocket)</option>
              <option value="custom">自定义分离接口 (独立 ASR / LLM / 流式 TTS)</option>
            </select>
          </div>

          <div id="ai-pane-ha" class="note">
            当前由 Home Assistant 接管语音交互；可在「Voice」页面管理唤醒词、麦克风阵列与声源定位。
          </div>

          <div id="ai-pane-bailian" hidden>
            <div class="ai-field">
              <label for="ai-bl-key">DashScope API Key</label>
              <div class="ai-secret">
                <input id="ai-bl-key" type="password" autocomplete="off" spellcheck="false" placeholder="sk-...">
                <button type="button" class="ghost" data-toggle-secret="ai-bl-key">显示</button>
                <button type="button" class="ghost danger" id="ai-bl-key-clear" hidden>清除</button>
              </div>
            </div>
            <div class="ai-field">
              <label for="ai-bl-model">Qwen4 对话模型</label>
              <div class="ai-model-pair">
                <select id="ai-bl-model-preset">
                  <option value="qwen4-max">qwen4-max</option>
                  <option value="qwen4-35b-a3b">qwen4-35b-a3b</option>
                  <option value="custom">自定义模型 ID</option>
                </select>
                <input id="ai-bl-model" type="text" placeholder="qwen4-max">
              </div>
            </div>
            <div class="ai-grid">
              <div class="ai-field"><label for="ai-bl-asr">流式 ASR 模型</label><input id="ai-bl-asr" type="text"></div>
              <div class="ai-field"><label for="ai-bl-tts">流式 TTS 模型</label><input id="ai-bl-tts" type="text"></div>
              <div class="ai-field"><label for="ai-bl-voice">TTS 音色</label><input id="ai-bl-voice" type="text" placeholder="longanyang"></div>
              <div class="ai-field"><label for="ai-bl-wsid">Workspace ID（可选）</label><input id="ai-bl-wsid" type="text"></div>
            </div>
            <details class="more"><summary data-i18n="ai.advanced"></summary>
              <div class="ai-field"><label for="ai-bl-base">Chat Base URL</label><input id="ai-bl-base" type="text"></div>
              <div class="ai-field"><label for="ai-bl-ws">WebSocket URL</label><input id="ai-bl-ws" type="text"></div>
            </details>
          </div>

          <div id="ai-pane-deepseek" hidden>
            <div class="ai-field">
              <label for="ai-ds-key">DeepSeek API Key</label>
              <div class="ai-secret">
                <input id="ai-ds-key" type="password" autocomplete="off" spellcheck="false" placeholder="sk-...">
                <button type="button" class="ghost" data-toggle-secret="ai-ds-key">显示</button>
                <button type="button" class="ghost danger" id="ai-ds-key-clear" hidden>清除</button>
              </div>
            </div>
            <div class="ai-field">
              <label for="ai-ds-model">对话模型</label>
              <div class="ai-model-pair">
                <select id="ai-ds-model-preset">
                  <option value="deepseek-chat">deepseek-chat</option>
                  <option value="deepseek-flash">deepseek-flash</option>
                  <option value="deepseek-v4-pro">deepseek-v4-pro</option>
                  <option value="deepseek-reasoner">deepseek-reasoner</option>
                  <option value="custom">自定义模型 ID</option>
                </select>
                <input id="ai-ds-model" type="text" placeholder="deepseek-chat">
              </div>
            </div>
            <div class="ai-field">
              <label for="ai-ds-voice">TTS 音色</label>
              <select id="ai-ds-voice">
                <option value="stella">stella（女声）</option>
                <option value="tide">tide（男声）</option>
              </select>
            </div>
            <label class="ai-check"><input type="checkbox" id="ai-ds-fastjudge"> 模糊短词启用 DeepSeek 语义判别（降低误打断）</label>
            <label class="ai-check"><input type="checkbox" id="ai-ds-bailian-asr"> 若已填写百炼 Key，复用百炼流式 ASR 加速语义打断</label>
            <details class="more"><summary data-i18n="ai.advanced"></summary>
              <div class="ai-field"><label for="ai-ds-base">API Base URL</label><input id="ai-ds-base" type="text"></div>
            </details>
          </div>

          <div id="ai-pane-lingxin" hidden>
            <div class="ai-grid">
              <div class="ai-field"><label for="ai-lx-appid">App ID</label><input id="ai-lx-appid" type="text"></div>
              <div class="ai-field"><label for="ai-lx-sn">设备 SN</label><input id="ai-lx-sn" type="text"></div>
            </div>
            <div class="ai-field">
              <label for="ai-lx-appkey">App Key (Device License)</label>
              <div class="ai-secret">
                <input id="ai-lx-appkey" type="password" autocomplete="off" spellcheck="false" placeholder="AppKey">
                <button type="button" class="ghost" data-toggle-secret="ai-lx-appkey">显示</button>
                <button type="button" class="ghost danger" id="ai-lx-key-clear" hidden>清除</button>
              </div>
            </div>
            <div class="ai-grid">
              <div class="ai-field"><label for="ai-lx-code">AI App Code</label><input id="ai-lx-code" type="text" placeholder="app_t_..."></div>
              <div class="ai-field">
                <label for="ai-lx-fmt">下行音频格式</label>
                <select id="ai-lx-fmt">
                  <option value="auto">自动识别 (MP3 / PCM 16K)</option>
                  <option value="mp3">MP3</option>
                  <option value="pcm16k">PCM 16K</option>
                </select>
              </div>
              <div class="ai-field">
                <label for="ai-lx-fc">流控速率 (KB/s)</label>
                <select id="ai-lx-fc">
                  <option value="0">不限速</option>
                  <option value="32">32 KB/s</option>
                  <option value="64">64 KB/s</option>
                  <option value="128">128 KB/s</option>
                  <option value="256">256 KB/s</option>
                </select>
              </div>
            </div>
            <details class="more"><summary data-i18n="ai.advanced"></summary>
              <div class="ai-field"><label for="ai-lx-ws">WebSocket URL</label><input id="ai-lx-ws" type="text"></div>
            </details>
          </div>

          <div id="ai-pane-custom" hidden>
            <p class="note">三段 API 各自独立，兼容 OpenAI 标准接口（可自由混搭硅基流动、One-API、自建 Whisper / Kokoro / FishSpeech 等，TTS 采用句级流水线 + HTTP 分块流式播放）。</p>
            <h4 style="margin:10px 0 6px">1. ASR 语音识别</h4>
            <div class="ai-field"><label for="ai-cu-asr-base">ASR API Base URL（自动补 /audio/transcriptions，也可填完整地址）</label><input id="ai-cu-asr-base" type="text" placeholder="https://api.openai.com/v1"></div>
            <div class="ai-field">
              <label for="ai-cu-asr-key">ASR API Key（无鉴权本地服务可留空）</label>
              <div class="ai-secret">
                <input id="ai-cu-asr-key" type="password" autocomplete="off" spellcheck="false" placeholder="sk-... (可选)">
                <button type="button" class="ghost" data-toggle-secret="ai-cu-asr-key">显示</button>
                <button type="button" class="ghost danger" id="ai-cu-asr-key-clear" hidden>清除</button>
              </div>
            </div>
            <div class="ai-grid">
              <div class="ai-field"><label for="ai-cu-asr-model">ASR 模型</label><input id="ai-cu-asr-model" type="text" placeholder="whisper-1"></div>
              <div class="ai-field"><label for="ai-cu-asr-lang">识别语言（可选）</label><input id="ai-cu-asr-lang" type="text" placeholder="zh"></div>
            </div>

            <h4 style="margin:12px 0 6px">2. LLM 对话模型</h4>
            <div class="ai-field"><label for="ai-cu-llm-base">LLM API Base URL（自动补 /chat/completions）</label><input id="ai-cu-llm-base" type="text" placeholder="https://api.openai.com/v1"></div>
            <div class="ai-field">
              <label for="ai-cu-llm-key">LLM API Key</label>
              <div class="ai-secret">
                <input id="ai-cu-llm-key" type="password" autocomplete="off" spellcheck="false" placeholder="sk-...">
                <button type="button" class="ghost" data-toggle-secret="ai-cu-llm-key">显示</button>
                <button type="button" class="ghost danger" id="ai-cu-llm-key-clear" hidden>清除</button>
              </div>
            </div>
            <div class="ai-field"><label for="ai-cu-llm-model">LLM 模型 ID</label><input id="ai-cu-llm-model" type="text" placeholder="gpt-4o-mini"></div>

            <h4 style="margin:12px 0 6px">3. TTS 流式语音合成</h4>
            <div class="ai-field"><label for="ai-cu-tts-base">TTS API Base URL（自动补 /audio/speech，也可填完整地址）</label><input id="ai-cu-tts-base" type="text" placeholder="https://api.openai.com/v1"></div>
            <div class="ai-field">
              <label for="ai-cu-tts-key">TTS API Key（无鉴权本地服务可留空）</label>
              <div class="ai-secret">
                <input id="ai-cu-tts-key" type="password" autocomplete="off" spellcheck="false" placeholder="sk-... (可选)">
                <button type="button" class="ghost" data-toggle-secret="ai-cu-tts-key">显示</button>
                <button type="button" class="ghost danger" id="ai-cu-tts-key-clear" hidden>清除</button>
              </div>
            </div>
            <div class="ai-grid">
              <div class="ai-field"><label for="ai-cu-tts-model">TTS 模型</label><input id="ai-cu-tts-model" type="text" placeholder="tts-1"></div>
              <div class="ai-field"><label for="ai-cu-tts-voice">TTS 音色</label><input id="ai-cu-tts-voice" type="text" placeholder="alloy"></div>
              <div class="ai-field">
                <label for="ai-cu-tts-fmt">流式音频格式</label>
                <select id="ai-cu-tts-fmt">
                  <option value="pcm">PCM 原始流（推荐，零解码延迟）</option>
                  <option value="mp3">MP3 流式（经 ffmpeg 实时解码）</option>
                  <option value="wav">WAV 流式（自动剥离头部直通）</option>
                </select>
              </div>
              <div class="ai-field">
                <label for="ai-cu-tts-rate">PCM/WAV 采样率</label>
                <select id="ai-cu-tts-rate">
                  <option value="16000">16000 Hz</option>
                  <option value="22050">22050 Hz</option>
                  <option value="24000">24000 Hz（OpenAI 默认）</option>
                  <option value="32000">32000 Hz</option>
                  <option value="44100">44100 Hz</option>
                  <option value="48000">48000 Hz</option>
                </select>
              </div>
              <div class="ai-field"><label for="ai-cu-tts-speed">语速（0.5–2.0）</label><input id="ai-cu-tts-speed" type="number" min="0.5" max="2.0" step="0.1" value="1.0"></div>
            </div>
          </div>

          <div id="ai-pane-common" hidden>
            <div id="ai-common-llm">
              <div class="ai-field"><label for="ai-sys" data-i18n="ai.sysPrompt"></label><textarea id="ai-sys" rows="2"></textarea></div>
              <label class="ai-check"><input type="checkbox" id="ai-continuous"> 开启连续对话（关闭后为单次对话，每轮回复后自动待机）</label>
              <div class="ai-grid">
                <div class="ai-field"><label for="ai-timeout" data-i18n="ai.timeout"></label><input id="ai-timeout" type="number" min="5" max="120"></div>
                <div class="ai-field"><label for="ai-maxhist" data-i18n="ai.maxHist"></label><input id="ai-maxhist" type="number" min="2" max="30"></div>
              </div>
            </div>
            <label class="ai-check"><input type="checkbox" id="ai-barge"> <span data-i18n="ai.bargeEnable"></span></label>
            <div class="ai-grid">
              <div class="ai-field">
                <label for="ai-sens" data-i18n="ai.bargeSens"></label>
                <select id="ai-sens">
                  <option value="low">低（防误触）</option>
                  <option value="medium">中（推荐）</option>
                  <option value="high">高（灵敏）</option>
                </select>
              </div>
              <div class="ai-field"><label for="ai-back" data-i18n="ai.backchannels"></label><input id="ai-back" type="text"></div>
            </div>
          </div>

          <div class="bar"><button type="button" class="pri" id="ai-btn-save" data-i18n="ai.saveBtn"></button></div>
        </div>
      </div>
      <div class="col">
        <div class="card">
          <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-chat"></use></svg><span data-i18n="ai.chatCard"></span></h3><span class="pill" id="ai-hist-count">0</span></div>
          <div class="ai-chat" id="ai-chat-list"></div>
          <div class="ai-live" id="ai-live-box" hidden></div>
          <form class="sayrow" id="ai-send-form">
            <input id="ai-send-input" type="text" maxlength="1000" autocomplete="off" data-i18n-ph="ai.sendPh">
            <button type="submit" class="pri" id="ai-send-btn" data-i18n="ai.sendBtn"></button>
          </form>
        </div>
      </div>
    </div>
  `;
  $("view-voice").after(section);

  const cfgCard = $("ai-cfg-card");
  let cfgDirty = false;
  let cfgSaving = false;
  let lastSnap = null;
  let clearBlKey = false, clearDsKey = false, clearLxKey = false;
  let clearCuAsrKey = false, clearCuLlmKey = false, clearCuTtsKey = false;

  const providerLabels = {
    ha: "Home Assistant",
    bailian: "阿里云百炼 (Qwen4)",
    deepseek: "DeepSeek",
    lingxin: "阿里云灵芯",
    custom: "自定义分离接口",
  };

  function syncProviderPanes() {
    const p = $("ai-provider").value;
    $("ai-pane-ha").hidden = p !== "ha";
    $("ai-pane-bailian").hidden = p !== "bailian";
    $("ai-pane-deepseek").hidden = p !== "deepseek";
    $("ai-pane-lingxin").hidden = p !== "lingxin";
    $("ai-pane-custom").hidden = p !== "custom";
    $("ai-pane-common").hidden = p === "ha";
    $("ai-common-llm").hidden = p === "lingxin";
  }

  function bindPreset(presetId, inputId) {
    const sel = $(presetId), inp = $(inputId);
    sel.addEventListener("change", () => {
      cfgDirty = true;
      if (sel.value !== "custom") inp.value = sel.value;
    });
    inp.addEventListener("input", () => {
      cfgDirty = true;
      const opt = Array.from(sel.options).find(o => o.value === inp.value && o.value !== "custom");
      sel.value = opt ? opt.value : "custom";
    });
  }
  bindPreset("ai-bl-model-preset", "ai-bl-model");
  bindPreset("ai-ds-model-preset", "ai-ds-model");

  for (const elNode of cfgCard.querySelectorAll("input, select, textarea")) {
    elNode.addEventListener("input", () => { cfgDirty = true; });
    elNode.addEventListener("change", () => { cfgDirty = true; });
  }
  $("ai-provider").addEventListener("change", syncProviderPanes);
  $("ai-continuous").addEventListener("change", () => {
    $("ai-timeout").disabled = !$("ai-continuous").checked;
  });

  for (const btn of cfgCard.querySelectorAll("[data-toggle-secret]")) {
    btn.addEventListener("click", () => {
      const inp = $(btn.dataset.toggleSecret);
      const show = inp.type === "password";
      inp.type = show ? "text" : "password";
      btn.textContent = show ? "隐藏" : "显示";
    });
  }
  $("ai-bl-key-clear").onclick = () => { clearBlKey = true; $("ai-bl-key").value = ""; $("ai-bl-key").placeholder = "sk-... (保存后清空)"; cfgDirty = true; };
  $("ai-ds-key-clear").onclick = () => { clearDsKey = true; $("ai-ds-key").value = ""; $("ai-ds-key").placeholder = "sk-... (保存后清空)"; cfgDirty = true; };
  $("ai-lx-key-clear").onclick = () => { clearLxKey = true; $("ai-lx-appkey").value = ""; $("ai-lx-appkey").placeholder = "AppKey (保存后清空)"; cfgDirty = true; };
  $("ai-cu-asr-key-clear").onclick = () => { clearCuAsrKey = true; $("ai-cu-asr-key").value = ""; $("ai-cu-asr-key").placeholder = "sk-... (保存后清空)"; cfgDirty = true; };
  $("ai-cu-llm-key-clear").onclick = () => { clearCuLlmKey = true; $("ai-cu-llm-key").value = ""; $("ai-cu-llm-key").placeholder = "sk-... (保存后清空)"; cfgDirty = true; };
  $("ai-cu-tts-key-clear").onclick = () => { clearCuTtsKey = true; $("ai-cu-tts-key").value = ""; $("ai-cu-tts-key").placeholder = "sk-... (保存后清空)"; cfgDirty = true; };

  function syncPreset(presetId, inputId, val) {
    $(inputId).value = val || "";
    const sel = $(presetId);
    const opt = Array.from(sel.options).find(o => o.value === val && o.value !== "custom");
    sel.value = opt ? opt.value : "custom";
  }

  function renderAssistantData(data) {
    if (!data) return;
    lastSnap = data;
    const cfg = data.config || {};
    const st = data.status || {};
    const hist = data.history || [];

    const phase = st.phase || "idle";
    const phaseText = t("ai.phase." + phase) || phase;
    $("ai-phase-pill").textContent = phaseText;
    $("ai-phase-pill").className = "pill " + (phase === "error" ? "warn" : phase !== "idle" ? "on" : "");
    $("ai-st-provider").textContent = providerLabels[st.provider || cfg.provider] || st.provider || DASH;
    $("ai-st-phase").textContent = phaseText + (st.connected ? " · WS 在线" : "");
    $("ai-st-pcm").textContent = st.pcmConnected ? "已连接 (16kHz 硬件 AEC)" : "未连接（等待语音服务）";
    $("ai-st-vad").textContent = st.pcmConnected
      ? `${st.vadSpeaking ? "检测到人声" : "静音"} (${Number(st.vadDbfs ?? -96).toFixed(1)} dBFS)`
      : DASH;
    $("ai-st-wake").textContent = st.lastWakeWord
      ? `${st.lastWakeWord} (${new Date((st.lastWakeAt || 0) * 1000).toLocaleTimeString()})`
      : DASH;
    $("ai-st-speaker").textContent = st.currentSpeaker
      ? (st.currentSpeakerScore > 0 ? `${st.currentSpeaker} (${Number(st.currentSpeakerScore).toFixed(2)})` : st.currentSpeaker)
      : DASH;
    $("ai-st-turns").textContent = `${st.currentTurn ?? 0} / ${st.bargeInCount ?? 0}`;

    const isLx = (cfg.provider || st.provider) === "lingxin";
    $("ai-seq-dt").hidden = $("ai-st-seq").hidden = !isLx;
    if (isLx) {
      $("ai-st-seq").textContent = `会话 #${st.lingxinSessionSeq ?? 0} · 轮次 #${st.lingxinRoundSeq ?? 0}`;
    }

    $("ai-st-err").hidden = !st.lastError;
    $("ai-st-err").textContent = st.lastError || "";

    const editable = isAdmin() && !cfgSaving;
    const isHA = (cfg.provider || "ha") === "ha";
    $("ai-btn-start").disabled = !editable || isHA;
    $("ai-btn-stop").disabled = !editable || isHA || phase === "idle";
    $("ai-btn-clear").disabled = !editable || hist.length === 0;
    $("ai-send-input").disabled = !editable || isHA || cfg.provider === "lingxin";
    $("ai-send-btn").disabled = $("ai-send-input").disabled;

    if (!cfgDirty && !cfgCard.contains(document.activeElement)) {
      $("ai-provider").value = cfg.provider || "ha";
      syncProviderPanes();
      $("ai-sys").value = cfg.systemPrompt || "";
      $("ai-continuous").checked = cfg.continuousEnabled !== false;
      $("ai-timeout").value = String(cfg.continuousTimeoutSec ?? 15);
      $("ai-timeout").disabled = !$("ai-continuous").checked;
      $("ai-maxhist").value = String(cfg.maxHistoryTurns ?? 12);
      $("ai-barge").checked = cfg.bargeInEnabled !== false;
      $("ai-sens").value = cfg.bargeInSensitivity || "medium";
      $("ai-back").value = cfg.backchannelWords || "";

      const bl = cfg.bailian || {};
      $("ai-bl-key").value = "";
      $("ai-bl-key").placeholder = bl.apiKeySet ? `已保存 ${bl.apiKeyMask}（留空保持不变）` : "sk-...";
      $("ai-bl-key-clear").hidden = !bl.apiKeySet;
      syncPreset("ai-bl-model-preset", "ai-bl-model", bl.model || "qwen4-max");
      $("ai-bl-asr").value = bl.asrModel || "fun-asr-realtime";
      $("ai-bl-tts").value = bl.ttsModel || "cosyvoice-v3-flash";
      $("ai-bl-voice").value = bl.ttsVoice || "longanyang";
      $("ai-bl-wsid").value = bl.workspaceId || "";
      $("ai-bl-base").value = bl.baseUrl || "";
      $("ai-bl-ws").value = bl.wsUrl || "";

      const ds = cfg.deepseek || {};
      $("ai-ds-key").value = "";
      $("ai-ds-key").placeholder = ds.apiKeySet ? `已保存 ${ds.apiKeyMask}（留空保持不变）` : "sk-...";
      $("ai-ds-key-clear").hidden = !ds.apiKeySet;
      syncPreset("ai-ds-model-preset", "ai-ds-model", ds.model || "deepseek-chat");
      $("ai-ds-voice").value = ds.ttsVoice || "stella";
      $("ai-ds-fastjudge").checked = ds.fastJudge !== false;
      $("ai-ds-bailian-asr").checked = !!ds.useBailianAsr;
      $("ai-ds-base").value = ds.baseUrl || "";

      const lx = cfg.lingxin || {};
      $("ai-lx-appid").value = lx.appId || "";
      $("ai-lx-sn").value = lx.sn || "";
      $("ai-lx-appkey").value = "";
      $("ai-lx-appkey").placeholder = lx.appKeySet ? `已保存 ${lx.appKeyMask}（留空保持不变）` : "AppKey";
      $("ai-lx-key-clear").hidden = !lx.appKeySet;
      $("ai-lx-code").value = lx.aiAppCode || "";
      $("ai-lx-fmt").value = lx.audioFormat || "auto";
      $("ai-lx-fc").value = String(lx.flowControlKb ?? 0);
      $("ai-lx-ws").value = lx.wsUrl || "";

      const cu = cfg.custom || {};
      $("ai-cu-asr-base").value = cu.asrBaseUrl || "https://api.openai.com/v1";
      $("ai-cu-asr-key").value = "";
      $("ai-cu-asr-key").placeholder = cu.asrApiKeySet ? `已保存 ${cu.asrApiKeyMask}（留空保持不变）` : "sk-... (可选)";
      $("ai-cu-asr-key-clear").hidden = !cu.asrApiKeySet;
      $("ai-cu-asr-model").value = cu.asrModel || "whisper-1";
      $("ai-cu-asr-lang").value = cu.asrLanguage ?? "zh";
      $("ai-cu-llm-base").value = cu.llmBaseUrl || "https://api.openai.com/v1";
      $("ai-cu-llm-key").value = "";
      $("ai-cu-llm-key").placeholder = cu.llmApiKeySet ? `已保存 ${cu.llmApiKeyMask}（留空保持不变）` : "sk-...";
      $("ai-cu-llm-key-clear").hidden = !cu.llmApiKeySet;
      $("ai-cu-llm-model").value = cu.llmModel || "gpt-4o-mini";
      $("ai-cu-tts-base").value = cu.ttsBaseUrl || "https://api.openai.com/v1";
      $("ai-cu-tts-key").value = "";
      $("ai-cu-tts-key").placeholder = cu.ttsApiKeySet ? `已保存 ${cu.ttsApiKeyMask}（留空保持不变）` : "sk-... (可选)";
      $("ai-cu-tts-key-clear").hidden = !cu.ttsApiKeySet;
      $("ai-cu-tts-model").value = cu.ttsModel || "tts-1";
      $("ai-cu-tts-voice").value = cu.ttsVoice || "alloy";
      $("ai-cu-tts-fmt").value = cu.ttsFormat || "pcm";
      $("ai-cu-tts-rate").value = String(cu.ttsSampleRate || 24000);
      $("ai-cu-tts-speed").value = String(cu.ttsSpeed ?? 1.0);
    }
    $("ai-btn-save").disabled = !editable;

    const list = $("ai-chat-list");
    $("ai-hist-count").textContent = String(hist.length);
    const sig = JSON.stringify([lang, hist]);
    if (list.dataset.sig !== sig) {
      const nearBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 60;
      list.dataset.sig = sig;
      if (hist.length === 0) {
        list.replaceChildren(el("div", "ai-empty", t("ai.noHistory")));
      } else {
        const nodes = hist.map((m) => {
          const box = el("div", "ai-msg " + (m.role === "user" ? "user" : "assistant"));
          const meta = el("div", "ai-msg-meta");
          const who = m.role === "user" ? (m.speakerName || t("ai.user")) : t("ai.assistant");
          const ts = m.timestamp ? new Date(m.timestamp * 1000).toLocaleTimeString() : "";
          const parts = [who, providerLabels[m.provider] || m.provider, m.model, ts].filter(Boolean);
          if (m.latencyMs) parts.push(`${m.latencyMs}ms`);
          meta.append(el("span", "", parts.join(" · ")));
          if (m.role === "user" && m.speakerName) {
            const scoreTxt = m.speakerScore > 0 ? ` ${Number(m.speakerScore).toFixed(2)}` : "";
            meta.append(el("span", "pill on", `${m.speakerName}${scoreTxt}`));
          }
          if (m.interrupted) meta.append(el("span", "pill warn", t("ai.interrupted")));
          const body = el("div", "", m.text || "");
          box.append(meta, body);
          return box;
        });
        list.replaceChildren(...nodes);
      }
      if (nearBottom || hist.length > 0) list.scrollTop = list.scrollHeight;
    }

    const liveLines = [];
    if (st.liveUserText) liveLines.push(`识别中：${st.liveUserText}`);
    if (st.liveAssistantText) liveLines.push(`回复中：${st.liveAssistantText}`);
    $("ai-live-box").hidden = liveLines.length === 0;
    $("ai-live-box").textContent = liveLines.join("\n");
  }

  async function refreshAssistant() {
    try {
      const data = await boardRequest("assistant", undefined, 5000);
      renderAssistantData(data);
    } catch {}
  }

  $("ai-btn-save").onclick = async () => {
    if (cfgSaving) return;
    cfgSaving = $("ai-btn-save").disabled = true;
    $("ai-btn-save").textContent = t("ai.saving");
    try {
      const body = {
        provider: $("ai-provider").value,
        systemPrompt: $("ai-sys").value,
        continuousEnabled: $("ai-continuous").checked,
        continuousTimeoutSec: Number.parseInt($("ai-timeout").value, 10) || 15,
        maxHistoryTurns: Number.parseInt($("ai-maxhist").value, 10) || 12,
        bargeInEnabled: $("ai-barge").checked,
        bargeInSensitivity: $("ai-sens").value,
        backchannelWords: $("ai-back").value,
        bailian: {
          apiKey: $("ai-bl-key").value,
          clearApiKey: clearBlKey,
          workspaceId: $("ai-bl-wsid").value,
          baseUrl: $("ai-bl-base").value,
          wsUrl: $("ai-bl-ws").value,
          model: $("ai-bl-model").value,
          asrModel: $("ai-bl-asr").value,
          ttsModel: $("ai-bl-tts").value,
          ttsVoice: $("ai-bl-voice").value,
        },
        deepseek: {
          apiKey: $("ai-ds-key").value,
          clearApiKey: clearDsKey,
          baseUrl: $("ai-ds-base").value,
          model: $("ai-ds-model").value,
          ttsVoice: $("ai-ds-voice").value,
          useBailianAsr: $("ai-ds-bailian-asr").checked,
          fastJudge: $("ai-ds-fastjudge").checked,
        },
        lingxin: {
          appId: $("ai-lx-appid").value,
          appKey: $("ai-lx-appkey").value,
          clearAppKey: clearLxKey,
          sn: $("ai-lx-sn").value,
          aiAppCode: $("ai-lx-code").value,
          wsUrl: $("ai-lx-ws").value,
          audioFormat: $("ai-lx-fmt").value,
          flowControlKb: Number.parseInt($("ai-lx-fc").value, 10) || 0,
        },
        custom: {
          asrBaseUrl: $("ai-cu-asr-base").value,
          asrApiKey: $("ai-cu-asr-key").value,
          clearAsrApiKey: clearCuAsrKey,
          asrModel: $("ai-cu-asr-model").value,
          asrLanguage: $("ai-cu-asr-lang").value,
          llmBaseUrl: $("ai-cu-llm-base").value,
          llmApiKey: $("ai-cu-llm-key").value,
          clearLlmApiKey: clearCuLlmKey,
          llmModel: $("ai-cu-llm-model").value,
          ttsBaseUrl: $("ai-cu-tts-base").value,
          ttsApiKey: $("ai-cu-tts-key").value,
          clearTtsApiKey: clearCuTtsKey,
          ttsModel: $("ai-cu-tts-model").value,
          ttsVoice: $("ai-cu-tts-voice").value,
          ttsFormat: $("ai-cu-tts-fmt").value,
          ttsSampleRate: Number.parseInt($("ai-cu-tts-rate").value, 10) || 24000,
          ttsSpeed: Number.parseFloat($("ai-cu-tts-speed").value) || 1.0,
        },
      };
      const res = await boardRequest("assistant-config", body, 10000);
      cfgDirty = clearBlKey = clearDsKey = clearLxKey = clearCuAsrKey = clearCuLlmKey = clearCuTtsKey = false;
      renderAssistantData(res);
      toast(t("ai.saved"));
    } catch (e) {
      toast(e.message);
    } finally {
      cfgSaving = false;
      $("ai-btn-save").textContent = t("ai.saveBtn");
      $("ai-btn-save").disabled = !isAdmin();
    }
  };

  async function runAction(action, extra) {
    try {
      const res = await boardRequest("assistant-action", { action, ...extra }, 10000);
      renderAssistantData(res);
    } catch (e) {
      toast(e.message);
    }
  }
  $("ai-btn-start").onclick = () => runAction("start");
  $("ai-btn-stop").onclick = () => runAction("stop");
  $("ai-btn-clear").onclick = () => runAction("clear-history");
  $("ai-send-form").onsubmit = async (ev) => {
    ev.preventDefault();
    const txt = $("ai-send-input").value.trim();
    if (!txt) return;
    $("ai-send-input").value = "";
    await runAction("send-text", { text: txt });
  };

  const upstreamShowView = showView;
  showView = function (name) {
    upstreamShowView(name);
    if ((name === "assistant" || (name === "overview" && !lastSnap)) && isAdmin()) refreshAssistant();
  };

  const upstreamAssistantState = assistantState;
  assistantState = function () {
    const p = lastSnap?.status?.provider;
    if (p && p !== "ha") {
      const st = lastSnap.status;
      const lbl = providerLabels[p] || p;
      const pt = t("ai.phase." + (st.phase || "idle")) || st.phase;
      return [`${lbl} · ${pt}`, st.phase === "error" ? "warn" : "on"];
    }
    return upstreamAssistantState();
  };

  every(1000, () => !document.hidden && view === "assistant" && isAdmin(), refreshAssistant);
  every(3000, () => !document.hidden && view === "overview" && isAdmin(), refreshAssistant);
}

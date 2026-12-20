// SPDX-License-Identifier: GPL-2.0-only
"use strict";

function initSpeedtestPage() {
  if (!$("view-wifi") || $("view-speedtest")) return;

  for (const [key, en, zh] of [
    ["nav.speedtest", "Speedtest", "网络测速"],
    ["st.lead", "Run public LibreSpeed tests (speedtest_cli_cn) or LAN throughput tests (iperf3 / iperf) from the speaker.", "在音箱本机发起国内公网测速（speedtest_cli_cn）或内网带宽压测（iperf3 / iperf），实时查看指标与完整输出。"],
    ["st.taskCard", "Launch speedtest", "发起测速任务"],
    ["st.tool", "Tool", "测速工具"],
    ["st.mode", "Mode", "运行模式"],
    ["st.serverPreset", "Speedtest node", "测速节点"],
    ["st.serverUrl", "Custom LibreSpeed URL", "自定义 LibreSpeed 地址"],
    ["st.host", "Target host / IP", "目标主机 / IP"],
    ["st.port", "Port", "端口"],
    ["st.duration", "Duration (s)", "测试时长（秒）"],
    ["st.parallel", "Streams", "并发连接数"],
    ["st.proto", "Protocol", "协议"],
    ["st.dir", "Direction", "方向"],
    ["st.oneOff", "Stop server after one client (-1)", "单次测试后自动退出 (-1)"],
    ["st.start", "Start test", "开始测速"],
    ["st.stop", "Stop test", "停止测速"],
    ["st.liveCard", "Live result & output", "实时测速结果与输出"],
    ["st.dl", "Download", "下载速率"],
    ["st.ul", "Upload", "上传速率"],
    ["st.ping", "Latency", "延迟"],
    ["st.jitter", "Jitter", "抖动"],
    ["st.histCard", "Speedtest history", "历史测速记录"],
    ["st.clear", "Clear history", "清空历史"],
    ["st.noHist", "No speedtest records yet.", "暂无历史测速记录。"],
    ["st.state.idle", "Idle", "空闲"],
    ["st.state.running", "Running", "测速中"],
    ["st.state.done", "Done", "已完成"],
    ["st.state.cancelled", "Cancelled", "已停止"],
    ["st.state.failed", "Failed", "失败"],
  ]) {
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
  }

  const navLink = document.createElement("a");
  navLink.href = "#speedtest";
  navLink.dataset.view = "speedtest";
  navLink.innerHTML = '<svg class="i" aria-hidden="true"><use href="#i-transfer"></use></svg><span data-i18n="nav.speedtest">Speedtest</span>';
  const btNav = document.querySelector('#nav a[data-view="bluetooth"]');
  if (btNav) btNav.after(navLink);
  VIEWS.push("speedtest");
  ADMIN_VIEWS.push("speedtest");

  const section = document.createElement("section");
  section.id = "view-speedtest";
  section.hidden = true;
  section.innerHTML = `
    <div class="vh"><div><p class="eyebrow" data-i18n="nav.connections">Connections</p><h2 data-i18n="nav.speedtest">Speedtest</h2><p class="lead" data-i18n="st.lead"></p></div></div>
    <div class="cols">
      <div class="col">
        <div class="card">
          <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-transfer"></use></svg><span data-i18n="st.taskCard"></span></h3><span class="pill" id="st-tools-pill">–</span></div>
          <div class="st-field">
            <label for="st-tool" data-i18n="st.tool"></label>
            <select id="st-tool">
              <option value="speedtest_cli_cn">speedtest_cli_cn (国内公网 LibreSpeed)</option>
              <option value="iperf3">iperf3 (TCP/UDP 局域网带宽)</option>
              <option value="iperf">iperf (v2 兼容带宽测试)</option>
            </select>
          </div>
          <div id="st-pane-cn">
            <div class="st-field">
              <label for="st-cn-preset" data-i18n="st.serverPreset"></label>
              <select id="st-cn-preset">
                <option value="">自动选择最优节点（并发 Ping）</option>
                <option value="https://test.ustc.edu.cn">中国科学技术大学 (test.ustc.edu.cn)</option>
                <option value="https://test.nju.edu.cn">南京大学 (test.nju.edu.cn)</option>
                <option value="custom">自定义服务器地址</option>
              </select>
            </div>
            <div class="st-field" id="st-cn-url-wrap" hidden>
              <label for="st-cn-url" data-i18n="st.serverUrl"></label>
              <input id="st-cn-url" type="url" placeholder="https://test.ustc.edu.cn">
            </div>
          </div>
          <div id="st-pane-iperf" hidden>
            <div class="st-grid">
              <div class="st-field">
                <label for="st-mode" data-i18n="st.mode"></label>
                <select id="st-mode">
                  <option value="client">客户端 (连接远端服务端)</option>
                  <option value="server">服务端 (本机监听测速)</option>
                </select>
              </div>
              <div class="st-field">
                <label for="st-port" data-i18n="st.port"></label>
                <input id="st-port" type="number" min="1" max="65535" value="5201">
              </div>
            </div>
            <div id="st-iperf-client">
              <div class="st-field">
                <label for="st-host" data-i18n="st.host"></label>
                <input id="st-host" type="text" placeholder="10.1.20.1">
              </div>
              <div class="st-grid">
                <div class="st-field">
                  <label for="st-dur" data-i18n="st.duration"></label>
                  <input id="st-dur" type="number" min="1" max="60" value="10">
                </div>
                <div class="st-field">
                  <label for="st-par" data-i18n="st.parallel"></label>
                  <input id="st-par" type="number" min="1" max="8" value="1">
                </div>
                <div class="st-field">
                  <label for="st-proto" data-i18n="st.proto"></label>
                  <select id="st-proto">
                    <option value="tcp">TCP</option>
                    <option value="udp">UDP</option>
                  </select>
                </div>
                <div class="st-field">
                  <label for="st-dir" data-i18n="st.dir"></label>
                  <select id="st-dir">
                    <option value="upload">上行 (设备 → 目标)</option>
                    <option value="download">下行 (目标 → 设备)</option>
                    <option value="bidir">双向并发</option>
                  </select>
                </div>
              </div>
            </div>
            <label class="st-check" id="st-oneoff-wrap" hidden><input type="checkbox" id="st-oneoff" checked> <span data-i18n="st.oneOff"></span></label>
          </div>
          <div class="bar">
            <button type="button" class="pri" id="st-btn-start" data-i18n="st.start"></button>
            <button type="button" class="ghost danger" id="st-btn-stop" data-i18n="st.stop"></button>
          </div>
        </div>
        <div class="card">
          <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-list"></use></svg><span data-i18n="st.histCard"></span></h3><button type="button" class="ghost" id="st-btn-clear" data-i18n="st.clear"></button></div>
          <div class="st-hist" id="st-hist-list"></div>
        </div>
      </div>
      <div class="col">
        <div class="card">
          <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-bolt"></use></svg><span data-i18n="st.liveCard"></span></h3><span class="pill" id="st-state-pill">–</span></div>
          <div class="st-metrics">
            <div class="st-metric"><small data-i18n="st.dl"></small><b id="st-m-dl">–</b></div>
            <div class="st-metric"><small data-i18n="st.ul"></small><b id="st-m-ul">–</b></div>
            <div class="st-metric"><small data-i18n="st.ping"></small><b id="st-m-ping">–</b></div>
            <div class="st-metric"><small data-i18n="st.jitter"></small><b id="st-m-jit">–</b></div>
          </div>
          <dl class="kv">
            <dt>命令</dt><dd class="mono" id="st-cmd">–</dd>
            <dt>服务器 / 目标</dt><dd id="st-target">–</dd>
          </dl>
          <pre class="st-log" id="st-log">准备就绪，选择工具并点击「开始测速」。</pre>
        </div>
      </div>
    </div>
  `;
  $("view-wifi").after(section);

  let currentTools = {};
  let busyAction = false;

  function syncFormFields() {
    const tool = $("st-tool").value;
    const isCN = tool === "speedtest_cli_cn";
    const isI3 = tool === "iperf3";
    const mode = $("st-mode").value;
    $("st-pane-cn").hidden = !isCN;
    $("st-pane-iperf").hidden = isCN;
    $("st-cn-url-wrap").hidden = $("st-cn-preset").value !== "custom";
    $("st-iperf-client").hidden = mode === "server";
    $("st-oneoff-wrap").hidden = !isI3 || mode !== "server";

    const portEl = $("st-port");
    if (!portEl.dataset.userEdited) {
      portEl.value = isI3 ? "5201" : "5001";
    }
    const dlOpt = $('st-dir option[value="download"]');
    if (dlOpt) {
      dlOpt.disabled = tool === "iperf";
      if (tool === "iperf" && $("st-dir").value === "download") $("st-dir").value = "upload";
    }
  }

  $("st-tool").addEventListener("change", syncFormFields);
  $("st-mode").addEventListener("change", syncFormFields);
  $("st-cn-preset").addEventListener("change", syncFormFields);
  $("st-port").addEventListener("input", () => { $("st-port").dataset.userEdited = "1"; });
  syncFormFields();

  function fmtMbps(v) { return v > 0 ? `${v.toFixed(2)} Mbps` : DASH; }
  function fmtMs(v) { return v > 0 ? `${v.toFixed(2)} ms` : DASH; }

  function renderSpeedtest(data) {
    if (!data) return;
    currentTools = data.tools || {};
    const availCount = Object.values(currentTools).filter(Boolean).length;
    $("st-tools-pill").textContent = `${availCount}/3 就绪`;
    $("st-tools-pill").className = "pill " + (availCount === 3 ? "on" : "warn");

    const act = data.active;
    const state = act?.state || "idle";
    const running = state === "running";
    $("st-state-pill").textContent = t("st.state." + state) || state;
    $("st-state-pill").className = "pill " + (state === "failed" ? "warn" : running || state === "done" ? "on" : "");

    const sum = act?.summary || {};
    const dl = sum.downloadMbps || (act?.tool !== "speedtest_cli_cn" && !sum.uploadMbps ? sum.bandwidthMbps : 0);
    const ul = sum.uploadMbps || 0;
    $("st-m-dl").textContent = fmtMbps(dl);
    $("st-m-ul").textContent = fmtMbps(ul);
    $("st-m-ping").textContent = fmtMs(sum.pingMs);
    $("st-m-jit").textContent = fmtMs(sum.jitterMs);
    $("st-cmd").textContent = act?.command || DASH;
    $("st-target").textContent = [sum.server || act?.target, sum.clientIp].filter(Boolean).join(" · ") || DASH;

    const logEl = $("st-log");
    const nearBottom = logEl.scrollHeight - logEl.scrollTop - logEl.clientHeight < 40;
    logEl.textContent = act?.output || (running ? "正在执行..." : "准备就绪，选择工具并点击「开始测速」。");
    if (running && nearBottom) logEl.scrollTop = logEl.scrollHeight;

    const editable = isAdmin() && !busyAction;
    $("st-btn-start").disabled = !editable || running;
    $("st-btn-stop").disabled = !editable || !running;

    const hist = data.history || [];
    $("st-btn-clear").disabled = !editable || hist.length === 0;
    const list = $("st-hist-list");
    const sig = JSON.stringify([lang, hist]);
    if (list.dataset.sig !== sig) {
      list.dataset.sig = sig;
      if (hist.length === 0) {
        list.replaceChildren(el("div", "empty", t("st.noHist")));
      } else {
        const items = hist.map((h) => {
          const det = document.createElement("details");
          const s = h.summary || {};
          const metrics = [];
          if (s.downloadMbps > 0) metrics.push(`↓ ${s.downloadMbps.toFixed(1)}M`);
          if (s.uploadMbps > 0) metrics.push(`↑ ${s.uploadMbps.toFixed(1)}M`);
          if (!s.downloadMbps && !s.uploadMbps && s.bandwidthMbps > 0) metrics.push(`${s.bandwidthMbps.toFixed(1)} Mbps`);
          if (s.pingMs > 0) metrics.push(`${s.pingMs.toFixed(1)} ms`);
          const ts = h.startedAt ? new Date(h.startedAt * 1000).toLocaleTimeString() : "";

          const sm = document.createElement("summary");
          const left = el("span", "", [ts, h.tool, h.target, metrics.join(" ")].filter(Boolean).join(" · "));
          const badge = el("span", "pill " + (h.state === "failed" ? "warn" : h.state === "done" ? "on" : ""), t("st.state." + h.state) || h.state);
          sm.append(left, badge);

          const pre = document.createElement("pre");
          pre.className = "st-log";
          pre.textContent = h.output || h.error || DASH;
          det.append(sm, pre);
          return det;
        });
        list.replaceChildren(...items);
      }
    }
  }

  async function refreshSpeedtest() {
    try {
      const data = await boardRequest("speedtest", undefined, 5000);
      renderSpeedtest(data);
    } catch {}
  }

  $("st-btn-start").onclick = async () => {
    if (busyAction) return;
    busyAction = true;
    try {
      const tool = $("st-tool").value;
      const body = { tool };
      if (tool === "speedtest_cli_cn") {
        const preset = $("st-cn-preset").value;
        body.serverUrl = preset === "custom" ? $("st-cn-url").value.trim() : preset;
      } else {
        body.mode = $("st-mode").value;
        body.port = Number.parseInt($("st-port").value, 10) || (tool === "iperf3" ? 5201 : 5001);
        body.protocol = $("st-proto").value;
        if (body.mode === "client") {
          body.host = $("st-host").value.trim();
          body.duration = Number.parseInt($("st-dur").value, 10) || 10;
          body.parallel = Number.parseInt($("st-par").value, 10) || 1;
          body.direction = $("st-dir").value;
        } else if (tool === "iperf3") {
          body.oneOff = $("st-oneoff").checked;
        }
      }
      const res = await boardRequest("speedtest-start", body, 8000);
      renderSpeedtest(res);
    } catch (e) {
      toast(e.message);
    } finally {
      busyAction = false;
    }
  };

  $("st-btn-stop").onclick = async () => {
    try {
      const res = await boardRequest("speedtest-stop", {}, 8000);
      renderSpeedtest(res);
    } catch (e) {
      toast(e.message);
    }
  };

  $("st-btn-clear").onclick = async () => {
    try {
      const res = await boardRequest("speedtest-clear", {}, 5000);
      renderSpeedtest(res);
    } catch (e) {
      toast(e.message);
    }
  };

  const upstreamShowView = showView;
  showView = function (name) {
    upstreamShowView(name);
    if (name === "speedtest" && isAdmin()) refreshSpeedtest();
  };

  every(1000, () => !document.hidden && view === "speedtest" && isAdmin(), refreshSpeedtest);
}

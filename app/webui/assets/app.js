// SPDX-License-Identifier: GPL-2.0-only
// Bind the original lidar views to the SL1 panel, music player and radio services.
"use strict";
const $ = (id) => document.getElementById(id);
const all = (q) => Array.from(document.querySelectorAll(q));
const set = (id, t) => {
  $(id).textContent = t ?? "–";
};
const disabled = (id, b) => {
  $(id).disabled = b;
};
const mib = (n) => (n / 1048576).toFixed(1) + " MiB";
const clock = (s) =>
  Math.floor(s / 60) + ":" + String(Math.floor(s % 60)).padStart(2, "0");
const sections = all('main section[id^="view-"]');
let language =
  localStorage.getItem("sl1-language") ||
  (/^en/i.test(navigator.language) ? "en" : "zh");
let theme = localStorage.getItem("theme") || "auto";
let state = null,
  busy = false,
  chosen = "",
  view = "overview",
  stableList = "",
  diagnostic = "log",
  lastLog = "",
  typingVolume = false;
const tr = (z, e) => (language === "zh" ? z : e);
const zh = {
  "bk.download": "下载备份",
  "bk.restore": "恢复备份…",
  "bk.title": "面板设置备份",
  "bt.addr": "地址",
  "bt.nearby": "附近设备",
  "bt.nearbyNote": "扫描附近可被发现的经典蓝牙设备。",
  "bt.radio": "蓝牙控制器",
  "bt.speaker": "音频接收",
  "com.cancel": "取消",
  "com.connecting": "连接中…",
  "com.download": "下载",
  "com.logout": "退出",
  "com.refresh": "刷新",
  "com.save": "保存",
  "com.scan": "扫描",
  "com.skip": "跳到内容",
  "com.volume": "音量",
  "dbg.follow": "跟随",
  "dbg.log": "内核日志",
  "dbg.procs": "进程",
  "dbg.storage": "存储",
  "dbg.storageTitle": "分区、挂载和模块",
  "feature.assistant": "语音唤醒",
  "feature.voice": "麦克风",
  "login.cred": "PIN 或密码",
  "login.go": "登录",
  "lr.now": "当前状态",
  "mu.add": "添加歌曲",
  "mu.choose": "选择音频文件",
  "mu.drop": "拖入音频，或选择文件",
  "mu.empty": "曲库为空",
  "mu.library": "音乐库",
  "mu.note": "音频在浏览器中转换，保存在音箱本次启动的内存中。",
  "nav.connections": "连接",
  "nav.debug": "诊断",
  "nav.device": "设备",
  "nav.menu": "菜单",
  "nav.more": "更多",
  "nav.music": "音乐",
  "nav.overview": "概览",
  "nav.ring": "指示灯",
  "nav.security": "访问设置",
  "nav.sound": "声音",
  "nav.speaker": "音箱",
  "nav.storage": "备份与存储",
  "nav.voice": "语音",
  "nav.wifi": "Wi-Fi",
  "pl.nothing": "未播放",
  "sec.login": "登录",
  "sys.about": "关于设备",
  "sys.release": "系统",
  "sys.running": "运行时间",
  "vc.assistant": "本地语音",
  "wf.band": "频段",
  "wf.connect": "连接",
  "wf.network": "无线网络",
  "wf.note": "通过 USB 或音箱热点设置家庭 Wi-Fi。",
  "wf.other": "其他网络…",
  "wf.rate": "速率",
  "wf.saved": "当前网络",
  "wf.ssid": "网络名称",
  "wf.pass": "Wi-Fi 密码",
  "dbg.filter": "筛选",
  "com.close": "关闭",
  "nav.close": "关闭菜单",
  "nav.system": "系统",
  "nav.files": "文件",
  "fb.note": "只读查看板级信息、声卡和网络状态。",
};
function translate() {
  document.documentElement.lang = tr("zh-CN", "en");
  for (const e of all("[data-i18n],[data-zh]")) {
    if (!e.dataset.original) e.dataset.original = e.innerHTML;
    const t = e.dataset.zh ?? zh[e.dataset.i18n];
    if (language === "zh" && t !== undefined) e.textContent = t;
    else e.innerHTML = e.dataset.original;
  }
  for (const e of all("[data-i18n-ph]")) {
    if (!e.dataset.enPh) e.dataset.enPh = e.placeholder;
    e.placeholder = tr(zh[e.dataset.i18nPh] || e.dataset.enPh, e.dataset.enPh);
  }
  for (const b of all("[data-lang]"))
    b.setAttribute("aria-checked", String(b.dataset.lang === language));
  set(
    "theme-label",
    tr("主题", "Theme") +
      " · " +
      {
        auto: tr("自动", "Auto"),
        light: tr("浅色", "Light"),
        dark: tr("深色", "Dark"),
      }[theme],
  );
  document.documentElement.dataset.theme =
    theme === "auto"
      ? matchMedia("(prefers-color-scheme:dark)").matches
        ? "dark"
        : "light"
      : theme;
}
function loginScreen() {
  state = null;
  $("login").hidden = false;
  document.body.classList.add("login");
  document.body.classList.remove("menu");
  $("main").inert = false;
}
async function api(action, body) {
  const r = await fetch(
    "/api/" + action,
    body === undefined
      ? {}
      : {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-SL1-Request": "1" },
          body: JSON.stringify(body),
        },
  );
  const data = await r.json();
  if (!r.ok) {
    if (r.status === 401 && action !== "login") loginScreen();
    throw Error(data.error || String(r.status));
  }
  return data;
}
function notice(msg) {
  const box = state ? $("toast") : $("login-msg");
  if (state) {
    set("toast-text", msg);
    box.className = "";
  } else box.textContent = msg;
  box.hidden = false;
}
function handle(id, fn) {
  $(id).addEventListener("click", async (e) => {
    e.preventDefault();
    try {
      await fn();
      await refresh();
    } catch (err) {
      notice(err.message);
    }
  });
}
function icon(b, name) {
  b.querySelector("use")?.setAttribute("href", "#i-" + name);
}
function tile(id, text, on) {
  const e = $(id);
  e.querySelector("b").textContent = text;
  e.classList.toggle("on", !!on);
}
function menu(open) {
  document.body.classList.toggle("menu", open);
  $("menu-open").setAttribute("aria-expanded", String(open));
  $("main").inert = open;
  if (open) $("menu-close").focus();
}
function navigate() {
  const name = location.hash.slice(1);
  view = sections.some((e) => e.id === "view-" + name) ? name : "overview";
  sections.forEach((e) => {
    e.hidden = e.id !== "view-" + view;
  });
  for (const a of all("nav a[data-view]")) {
    if (a.dataset.view === view) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
  menu(false);
  window.scrollTo(0, 0);
  if (state) extra().catch((e) => notice(e.message));
}
function fmtSong(s) {
  return state.songs.find((x) => x.ID === s);
}
function render() {
  if (!state) return;
  const s = state,
    p = s.panel,
    track = fmtSong(p?.track),
    sel = fmtSong(chosen);
  $("login").hidden = true;
  document.body.classList.remove("login");
  $("logout").hidden = false;
  $("conn").dataset.state = "ok";
  set("conn", tr("已连接", "Connected"));
  for (const slider of all(".vol")) {
    slider.disabled = !p;
    if (p && !typingVolume) {
      slider.value = p.sliderPercent;
      slider.style.setProperty("--b", p.sliderPercent + "%");
    }
  }
  for (const b of all(".mute")) {
    b.disabled = !p;
    b.setAttribute("aria-pressed", String(Boolean(p?.mediaMuted)));
    icon(b, p?.mediaMuted ? "mute" : "vol");
    b.title = tr("媒体静音", "Mute media");
  }
  for (const v of all(".vol-pct"))
    v.textContent = p ? p.sliderPercent + "%" : "–";
  for (const v of all(".vol-info"))
    v.textContent = p
      ? p.mediaMuted
        ? tr("媒体已静音", "Media muted")
        : (p.gainCentiDb / 100) + " dB"
      : "–";
  const mic = p
    ? p.muted
      ? tr("已静音", "Muted")
      : tr("已开启", "Enabled")
    : "–";
  tile("t-mic", mic, p && !p.muted);
  tile("t-voice", tr("离线识别待适配", "Offline engine pending"), false);
  tile("t-next", s.usbIP || "–", !!s.usbIP);
  tile(
    "t-wifi",
    s.wifi === "COMPLETED" ? s.ssid : tr("未连接", "Disconnected"),
    s.wifi === "COMPLETED",
  );
  tile("t-bt", s.btUp ? tr("已开启", "On") : tr("已关闭", "Off"), s.btUp);
  tile("t-dsp", p ? "0 dB" : "–", !!p);
  for (const e of all(".sl1-lamp")) {
    const rgb = s.led.map((x) => Number(x) || 0),
      peak = Math.max(...rgb);
    const shade = peak
      ? rgb.map((x) => Math.round((255 * x) / peak))
      : [0, 0, 0];
    e.setAttribute("fill", "rgb(" + shade.join(",") + ")");
    e.setAttribute("opacity", peak ? Math.pow(peak / 255, 0.3) : 0.2);
  }
  set("lr-mic", mic);
  set("lr-light", s.led.join(" / "));
  if (p && document.activeElement !== $("idle-color"))
    $("idle-color").value =
      "#" + p.rgb.map((n) => n.toString(16).padStart(2, "0")).join("");
  set("amp", "0 dB");
  set("fixed", tr("开机 / 休眠 / 解除", "Startup / sleep / resume"));
  set("mic", mic);
  set(
    "mic-toggle",
    p?.muted
      ? tr("解除麦克风静音", "Unmute microphones")
      : tr("麦克风静音", "Mute microphones"),
  );
  disabled("mic-toggle", !p);
  set(
    "wake",
    s.ivw
      ? tr(
          "叮咚叮咚 · 词库已安装，离线识别待适配",
          "Dingdong model installed · offline recognition pending",
        )
      : "–",
  );
  set(
    "aec",
    s.aec ? tr("本地处理程序已安装", "Local processor installed") : "–",
  );
  set(
    "cal",
    s.calibrated
      ? tr("有校准记录", "Calibration recorded")
      : tr("待校准", "Awaiting calibration"),
  );
  set("sys-model", s.model);
  set("release", "CMCC SL1 Linux");
  set("kernel", s.kernel);
  set("sys-uptime", Math.floor(s.uptime / 60) + " min");
  set("sys-usb", s.usbIP);
  set("sys-wifi", s.ip);
  set("wifi-ssid", s.ssid || "–");
  set("wifi-ipv4", s.ip || "–");
  set("wifi-state", s.wifi || "–");
  set("wifi-saved", s.ssid || "–");
  $("wifi-state").className = "pill " + (s.wifi === "COMPLETED" ? "on" : "");
  disabled("wifi-other", location.hostname !== s.usbIP && location.hostname !== "192.168.76.1");
  set(
    "bt-state",
    !s.bt ? "–" : s.btUp ? tr("已开启", "On") : tr("已关闭", "Off"),
  );
  set("bt-speaker", s.btSink && s.btUp ? tr("可接收手机音乐", "A2DP receiver ready") : tr("未就绪", "Unavailable"));
  const pairing = s.btPair || {}, pending = pairing.prompt || {};
  disabled("bt-pair", !s.btUp || !s.btSink || pairing.open);
  set("bt-pair", pairing.open ? tr("等待手机配对…", "Waiting for phone…") : tr("配对手机", "Pair phone"));
  $("bt-pair-prompt").hidden = !pending.ID;
  if ($("bt-pin").dataset.request !== pending.ID) {
    $("bt-pin").value = "";
    $("bt-pin").dataset.request = pending.ID || "";
  }
  const inputCode = pending.Kind === "pin" || pending.Kind === "passkey";
  $("bt-pin").hidden = !inputCode;
  if (pending.ID) {
    const instruction = inputCode ? tr("输入手机所示配对码", "Enter the code shown on the phone") :
      pending.Kind === "confirm" ? tr("核对手机上的数字", "Compare with the phone") + " " + pending.Code :
      tr("允许这台手机连接？", "Allow this phone to connect?");
    set("bt-pair-message", pending.Device + " · " + instruction);
  }
  disabled("bt-power", !s.btControl);
  $("bt-power").setAttribute("aria-checked", String(s.btUp));
  disabled("bt-scan", !s.btUp);
  disabled("bt-rename", !s.btUp);
  set(
    "auth-state",
    s.usbAuto
      ? tr("Wi-Fi 登录", "Wi-Fi login")
      : tr("USB 和 Wi-Fi 登录", "USB and Wi-Fi login"),
  );
  set(
    "usb-auto",
    s.usbAuto
      ? tr("USB 恢复 PIN 登录", "Require PIN on USB")
      : tr("允许 USB 免 PIN", "Allow USB without PIN"),
  );
  const title = track?.Title ?? sel?.Title ?? tr("未播放", "Nothing playing");
  set("p-title", title);
  set("np-title", title);
  set(
    "p-state",
    track ? (p.paused ? tr("已暂停", "Paused") : tr("播放中", "Playing")) : "",
  );
  set(
    "np-sub",
    track
      ? clock(p.position) + " / " + clock(track.Seconds)
      : tr("音乐库", "Music library"),
  );
  set("p-el", clock(track ? p.position : 0));
  set("p-dur", clock((track ?? sel)?.Seconds ?? 0));
  const duration = track?.Seconds || 0;
  $("p-fill").style.width =
    (duration ? Math.min(100, (100 * p.position) / duration) : 0) + "%";
  $("p-bar").classList.toggle("idle", !track);
  $("p-bar").setAttribute("aria-valuemax", Math.ceil(duration));
  $("p-bar").setAttribute("aria-valuenow", track ? p.position : 0);
  for (const id of ["p-toggle", "np-toggle"]) {
    disabled(id, !p || !s.songs.length);
    icon($(id), track && !p.paused ? "pause" : "play");
    $(id).ariaLabel =
      track && !p.paused ? tr("暂停", "Pause") : tr("播放", "Play");
  }
  disabled("p-prev", s.songs.length < 2);
  disabled("p-next", s.songs.length < 2);
  disabled("p-stop", !track);
  $("p-add").hidden = !!s.songs.length;
  set("storage", s.songs.length + " · " + mib(s.used) + " / " + mib(s.quota));
  $("storage-bar").style.width = (s.used * 100) / s.quota + "%";
  $("songs-empty").hidden = !!s.songs.length;
  const list = JSON.stringify([s.songs, p?.track, language]);
  if (list !== stableList) {
    stableList = list;
    $("songs").replaceChildren();
    for (const song of s.songs) {
      const li = document.createElement("li");
      const title = document.createElement("span");
      title.className = "stack";
      title.textContent = song.Title + " · " + clock(song.Seconds);
      const play = document.createElement("button");
      play.textContent = tr("播放", "Play");
      play.onclick = () => run(() => playSong(song.ID));
      const remove = document.createElement("button");
      remove.textContent = tr("移除", "Remove");
      remove.disabled = song.ID === p?.track;
      remove.onclick = () => run(() => api("remove", { id: song.ID }));
      li.append(title, play, remove);
      $("songs").append(li);
    }
  }
}
async function refresh() {
  if (busy) return;
  busy = true;
  try {
    const first = !state;
    state = await api("state");
    render();
    if (first) navigate();
  } catch (e) {
    if (state) {
      set("conn", tr("连接中断", "Disconnected"));
      $("conn").dataset.state = "bad";
    }
  } finally {
    busy = false;
  }
}
async function extra() {
  const here = view;
  if (here === "bluetooth") {
    const b = await api("bt-info", {});
    set("bt-name", b.name || b.saved);
    set("bt-addr", b.address || "–");
    $("bt-custom").placeholder = b.saved;
  }
  if (here === "files") {
    const files = await api("file", { name: "" });
    const list = $("fb-list");
    list.replaceChildren();
    set("fb-crumbs", tr("设备诊断文件", "Device diagnostic files"));
    for (const name of files) {
      const li = document.createElement("li"),
        b = document.createElement("button");
      b.className = "link";
      b.textContent = name;
      b.onclick = () =>
        run(async () => {
          const content = await api("file", { name });
          set("fb-name", name);
          set("fb-text", content);
          $("fb-view").hidden = false;
        });
      li.append(b);
      list.append(li);
    }
  }
  if (here === "wifi") {
    const w = await api("link", {});
    set("wifi-band", w.freq ? w.freq + " MHz" : "–");
    set("wifi-rate", w["tx bitrate"] || "–");
    set("wifi-signal", w.signal || "–");
  }
  if (here === "debug") {
    const result = await api("diag", { name: diagnostic });
    if (view !== here) return;
    if (diagnostic === "log") {
      lastLog = result;
      filterLog();
    } else set(diagnostic, result);
  }
}
function filterLog() {
  const q = $("log-filter").value.toLowerCase();
  set(
    "log",
    lastLog
      .split("\n")
      .filter((l) => l.toLowerCase().includes(q))
      .join("\n"),
  );
}
function run(fn) {
  return Promise.resolve()
    .then(fn)
    .then(refresh)
    .catch((e) => notice(e.message));
}
async function playSong(id) {
  if (!id) return;
  if (state.panel?.track) {
    await api("stop", {});
    for (let i = 0; i < 24; i++) {
      await new Promise((r) => setTimeout(r, 100));
      if (!(await api("state")).panel?.track) break;
    }
  }
  chosen = id;
  await api("play", { id });
}
function toggle() {
  const p = state.panel;
  return p?.track
    ? api("pause", { value: p.paused ? 0 : 1 })
    : playSong(fmtSong(chosen)?.ID ?? state.songs[0]?.ID);
}
function skip(by) {
  const s = state.songs,
    at = s.findIndex((x) => x.ID === (state.panel.track || chosen));
  return playSong(s[(Math.max(0, at) + by + s.length) % s.length]?.ID);
}
function seek(at) {
  const track = fmtSong(state.panel?.track);
  if (track)
    return api("seek", {
      value: Math.max(0, Math.min(Math.floor(track.Seconds), Math.floor(at))),
    });
}
function blobSave(data, title, type) {
  const a = document.createElement("a"),
    u = URL.createObjectURL(new Blob([data], { type }));
  a.href = u;
  a.download = title;
  a.click();
  setTimeout(() => URL.revokeObjectURL(u), 2000);
}
function loginBindings() {
  $("login-form").onsubmit = (e) => {
    e.preventDefault();
    run(async () => {
      await api("login", { password: $("login-cred").value });
      $("login-cred").value = "";
      $("login-msg").hidden = true;
    });
  };
  for (const b of all("[data-lang]"))
    b.onclick = () => {
      language = b.dataset.lang;
      localStorage.setItem("sl1-language", language);
      translate();
      render();
    };
  handle("theme", () => {
    const modes = ["auto", "light", "dark"];
    theme = modes[(modes.indexOf(theme) + 1) % 3];
    localStorage.setItem("theme", theme);
    translate();
  });
  $("menu-open").onclick = () => menu(true);
  $("menu-close").onclick = $("scrim").onclick = () => menu(false);
  for (const a of all("#nav a")) a.addEventListener("click", () => menu(false));
  addEventListener("keydown", (e) => {
    if (e.key === "Escape") menu(false);
  });
  addEventListener("hashchange", navigate);
  $("toast-close").onclick = () => {
    $("toast").hidden = true;
  };
  handle("logout", async () => {
    await api("logout", {});
    loginScreen();
  });
  handle("usb-auto", () => api("usb-auto", { value: state.usbAuto ? 0 : 1 }));
  handle("auth-save", async () => {
    await api("password", { password: $("new-pin").value });
    $("new-pin").value = "";
    loginScreen();
  });
}
function audioBindings() {
  for (const slider of all(".vol")) {
    slider.oninput = () => {
      typingVolume = true;
      for (const v of all(".vol-pct"))
        v.textContent = slider.value + "%";
    };
    slider.onchange = () =>
      run(async () => {
        try {
          await api("volume-percent", { value: +slider.value });
        } finally {
          typingVolume = false;
        }
      });
  }
  for (const b of all(".mute"))
    b.onclick = () =>
      run(() => api("media-mute", { value: state.panel.mediaMuted ? 0 : 1 }));
  handle("mic-toggle", () => api("mic", { value: state.panel.muted ? 0 : 1 }));
  handle("reset-color", () => api("rgb", { rgb: [28, 28, 28] }));
  $("idle-color").onchange = () =>
    run(() =>
      api("rgb", {
        rgb: $("idle-color")
          .value.slice(1)
          .match(/../g)
          .map((x) => parseInt(x, 16)),
      }),
    );
  for (const id of ["p-toggle", "np-toggle"]) handle(id, toggle);
  handle("p-stop", () => api("stop", {}));
  handle("p-prev", () => skip(-1));
  handle("p-next", () => skip(1));
  $("p-add").onclick = () => $("files").click();
  $("p-bar").onclick = (e) => {
    const rect = e.currentTarget.getBoundingClientRect();
    run(() =>
      seek(
        ((e.clientX - rect.left) / rect.width) *
          (fmtSong(state.panel.track)?.Seconds || 0),
      ),
    );
  };
  $("p-bar").onkeydown = (e) => {
    if (["ArrowLeft", "ArrowRight"].includes(e.key)) {
      e.preventDefault();
      run(() => seek(state.panel.position + (e.key === "ArrowLeft" ? -5 : 5)));
    }
  };
  let uploadQueue = Promise.resolve();
  function enqueue(files) {
    for (const file of files)
      uploadQueue = uploadQueue.then(async () => {
        const li = document.createElement("li");
        li.textContent = file.name + " …";
        $("uploads").append(li);
        try {
          const wav = await toWav(file, state.quota - state.used);
          const r = await fetch(
            "/api/upload?title=" + encodeURIComponent(file.name),
            {
              method: "POST",
              headers: {
                "X-SL1-Request": "1",
                "Content-Type": "application/octet-stream",
              },
              body: wav,
            },
          );
          if (!r.ok) throw Error((await r.json()).error);
          state = await api("state");
          render();
        } catch (e) {
          notice(e.message);
        } finally {
          li.remove();
        }
      });
  }
  $("files").onchange = () => {
    enqueue(Array.from($("files").files));
    $("files").value = "";
  };
  $("drop").ondragover = (e) => e.preventDefault();
  $("drop").ondrop = (e) => {
    e.preventDefault();
    enqueue(Array.from(e.dataTransfer.files));
  };
}
function networkBindings() {
  handle("bt-pair", () => api("bt-pair", {}));
  for (const [id, value] of [["bt-accept", 1], ["bt-decline", 0]]) {
    handle(id, () => api("bt-answer", { id: state.btPair.prompt.ID, value, password: $("bt-pin").value }));
  }
  handle("bt-power", async () => {
    await api("bt-power", { value: state.btUp ? 0 : 1 });
    await extra();
  });
  handle("bt-rename", async () => {
    await api("bt-name", { name: $("bt-custom").value });
    $("bt-custom").value = "";
    await extra();
  });
  for (const type of ["bt", "wifi"])
    handle(type + "-scan", async () => {
      const list = $(type + "-list");
      set(type + "-list", tr("扫描中…", "Scanning…"));
      try {
        const vals = await api(type + "-scan", {});
        list.replaceChildren();
        for (const val of vals) {
          const li = document.createElement("li");
          li.textContent = val;
          if (type === "wifi" && (location.hostname === state.usbIP || location.hostname === "192.168.76.1")) {
            const b = document.createElement("button");
            b.textContent = tr("选择", "Select");
            b.onclick = () => openWifi(val.split("  ·  ")[0]);
            li.append(b);
          }
          list.append(li);
        }
        if (!vals.length)
          list.textContent = tr("未发现设备", "No devices found");
      } catch (e) {
        list.replaceChildren();
        throw e;
      }
    });
  function openWifi(name) {
    $("wifi-ssid-in").value = name;
    $("wifi-form").hidden = false;
    $("wifi-pass-in").focus();
  }
  $("wifi-other").onclick = () => openWifi("");
  $("wifi-cancel").onclick = () => {
    $("wifi-form").hidden = true;
    $("wifi-pass-in").value = "";
  };
  $("wifi-form").onsubmit = (e) => {
    e.preventDefault();
    run(async () => {
      await api("wifi-join", {
        name: $("wifi-ssid-in").value,
        password: $("wifi-pass-in").value,
      });
      $("wifi-pass-in").value = "";
      $("wifi-form").hidden = true;
      await extra();
    });
  };
}
function deviceBindings() {
  $("fb-close").onclick = () => {
    $("fb-view").hidden = true;
  };
  handle("data-export", () => {
    const p = state.panel;
    blobSave(
      JSON.stringify(
        { device: "CMCC SL1", version: 2, level: p.percent, rgb: p.rgb },
        null,
        2,
      ),
      "sl1-panel.json",
      "application/json",
    );
  });
  $("data-pick").onclick = () => $("data-import").click();
  $("data-import").onchange = () =>
    run(async () => {
      const f = $("data-import").files[0];
      if (!f || f.size > 1024) throw Error(tr("无效备份", "Invalid backup"));
      const b = JSON.parse(await f.text());
      if (
        b.device !== "CMCC SL1" ||
        ![1, 2].includes(b.version) ||
        !Number.isInteger(b.level) ||
        b.level < 0 ||
        b.level > (b.version === 1 ? 11 : 100) ||
        !Array.isArray(b.rgb) ||
        b.rgb.length !== 3 ||
        !b.rgb.every((n) => Number.isInteger(n) && n >= 0 && n <= 255)
      )
        throw Error(tr("无效备份", "Invalid backup"));
      await api(b.version === 1 ? "volume" : "volume-percent", { value: b.level });
      await api("rgb", { rgb: b.rgb });
      $("data-import").value = "";
    });
  for (const b of all("#debug-tabs button"))
    b.onclick = () => {
      diagnostic = b.dataset.tab;
      for (const n of all("#debug-tabs button")) {
        n.setAttribute("aria-selected", String(n === b));
        $("tab-" + n.dataset.tab).hidden = n !== b;
      }
      run(extra);
    };
  for (const id of ["log-refresh", "procs-refresh", "sysinfo-refresh"])
    handle(id, extra);
  $("log-filter").oninput = filterLog;
  $("log-save").onclick = () =>
    blobSave($("log").textContent, "sl1-kernel.log", "text/plain");
}

// Browser-side conversion adapted from lidar-mainline decodeToStereo/encodeWav.
async function toWav(file, available) {
  const decoded = await new OfflineAudioContext(2, 1, 44100).decodeAudioData(
    await file.arrayBuffer(),
  );
  const full = Math.ceil(decoded.duration * 44100) * 4 + 44 <= available;
  const rate = full ? 44100 : 22050,
    channels = full ? 2 : 1,
    frames = Math.ceil(decoded.duration * rate);
  const bytes = frames * channels * 2;
  if (bytes + 44 > available)
    throw Error(
      tr("这首歌超过曲库剩余容量", "Track exceeds remaining library space"),
    );
  const context = new OfflineAudioContext(channels, frames, rate);
  const src = context.createBufferSource();
  src.buffer = decoded;
  src.connect(context.destination);
  src.start();
  const buf = await context.startRendering();
  const out = new ArrayBuffer(bytes + 44),
    v = new DataView(out);
  const tag = (offset, s) => {
    for (let i = 0; i < s.length; i++) v.setUint8(offset + i, s.charCodeAt(i));
  };
  tag(0, "RIFF");
  v.setUint32(4, bytes + 36, true);
  tag(8, "WAVE");
  tag(12, "fmt ");
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true);
  v.setUint16(22, channels, true);
  v.setUint32(24, rate, true);
  v.setUint32(28, rate * channels * 2, true);
  v.setUint16(32, channels * 2, true);
  v.setUint16(34, 16, true);
  tag(36, "data");
  v.setUint32(40, bytes, true);
  for (let ch = 0; ch < channels; ch++) {
    const data = buf.getChannelData(ch);
    for (let i = 0; i < frames; i++) {
      const x = Math.max(-1, Math.min(1, data[i]));
      v.setInt16(
        44 + 2 * (i * channels + ch),
        Math.round(x * (x < 0 ? 32768 : 32767)),
        true,
      );
    }
  }
  return out;
}

loginBindings();
audioBindings();
networkBindings();
deviceBindings();
translate();
navigate();
refresh();
setInterval(() => {
  if (state && !document.hidden) refresh();
}, 1800);
setInterval(() => {
  if (
    state &&
    view === "debug" &&
    diagnostic === "log" &&
    $("log-follow").checked &&
    !document.hidden
  )
    extra().catch((e) => notice(e.message));
}, 3500);

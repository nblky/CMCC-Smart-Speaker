// SPDX-License-Identifier: GPL-2.0-only
"use strict";
const onSetupAP = location.hostname === "192.168.76.1";
async function boardRequest(action, body, timeout = 8000) {
  const options = { signal: AbortSignal.timeout(timeout), cache: "no-store" };
  if (body !== undefined)
    Object.assign(options, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-CMCC-Request": "1" },
      body: JSON.stringify(body),
    });
  const response = await fetch("/api/" + action, options);
  const result = await response.json();
  if (!response.ok) {
    if (response.status === 401 && action !== "login") showLogin();
    throw new ApiError(result.error || response.statusText);
  }
  return result;
}

// One board snapshot can serve several simultaneous base widgets.
let cachedState,
  expires = 0;
function snapshot() {
  if (!cachedState || performance.now() >= expires) {
    expires = performance.now() + 750;
    cachedState = boardRequest("state").catch((e) => {
      expires = 0;
      throw e;
    });
  }
  return cachedState;
}
function playerState(s) {
  if (s.music?.source) return { duration: 0, ...s.music };
  const p = s.panel,
    song = s.songs.find((song) => song.ID === p?.track);
  return {
    state: song ? (p.paused ? "paused" : "playing") : "stopped",
    id: song?.ID || null,
    title: song?.Title || null,
    duration: song?.Seconds || 0,
    elapsed: p?.position || 0,
  };
}
const s1Speaker = document.title === "CMCC-S1";
const sl1Speaker = document.title === "CMCC-SL1";
const miniS1Speaker = document.title === "CMCC-MINI S1I";
const sharedVoice = s1Speaker || sl1Speaker;
const sharedRing = sharedVoice || miniS1Speaker;
const sharedFirmware = sharedVoice || miniS1Speaker;
function cmccS1Top(parent, scale) {
  const id = "cmcc-s1-" + speakerDrawings++;
  const cover = parent.appendChild(svg("g", {
    class: "speaker-top cmcc-s1-top",
    transform: "scale(" + scale + ") translate(-50 -50)",
  }));
  cover.innerHTML = `
    <defs>
      <radialGradient id="${id}-rim" cx="32%" cy="18%" r="90%">
        <stop stop-color="#b9c5c8"/><stop offset=".67" stop-color="#7e8a90"/><stop offset="1" stop-color="#414e56"/>
      </radialGradient>
      <radialGradient id="${id}-cover" cx="32%" cy="20%" r="88%">
        <stop stop-color="#edf2ef"/><stop offset=".72" stop-color="#cbd4d0"/><stop offset="1" stop-color="#a3afab"/>
      </radialGradient>
      <linearGradient id="${id}-pad" x2="1" y2="1">
        <stop stop-color="#b6c1bd"/><stop offset=".65" stop-color="#dce3df"/><stop offset="1" stop-color="#e3e9e6"/>
      </linearGradient>
      <filter id="${id}-glow" x="-50%" y="-50%" width="200%" height="200%">
        <feGaussianBlur stdDeviation="1.5"/>
      </filter>
      <path id="${id}-segment" d="M38.53 4.38a47 47 0 0 1 22.94 0"/>
    </defs>
    <circle cx="50" cy="50" r="49.8" fill="url(#${id}-rim)"/>
    <circle cx="50" cy="50" r="47.6" fill="#a4b2b4"/>
    <circle cx="50" cy="50" r="45.9" fill="url(#${id}-cover)"/>
    <circle cx="50" cy="50" r="29.1" fill="url(#${id}-pad)" stroke="#a8b4b0" stroke-opacity=".42" stroke-width=".6"/>
    <g fill="#303b3d" stroke="#eef4ee" stroke-opacity=".75" stroke-width=".48">
      <circle class="mic-hole" cx="50" cy="12" r="1.16"/><circle class="mic-hole" cx="88" cy="50" r="1.16"/>
      <circle class="mic-hole" cx="50" cy="88" r="1.16"/><circle class="mic-hole" cx="12" cy="50" r="1.16"/>
    </g>
    <circle cx="50" cy="50" r="9.5" fill="#e0e7e3"/>
    <circle cx="50" cy="50" r="8.4" fill="url(#${id}-cover)" stroke="#596461" stroke-width=".72"/>
    <g fill="none" stroke="#394744" stroke-width=".85" stroke-linecap="round" stroke-linejoin="round">
      <path class="phone-key" d="M48.1 47.4c-.7.4-.9 1.5-.4 2.5a6 6 0 0 0 2.5 2.5c.9.5 2.2.1 2.5-.7.2-.4-.9-1.4-1.3-1.4-.4 0-.6.4-.9.4-.5-.2-1.1-.8-1.3-1.3 0-.3.4-.5.4-.9-.1-.4-.9-1.4-1.5-1.1Z"/>
      <path class="mute-key" d="M49.1 31.7v-1.6a.9.9 0 1 1 1.8 0v2.1c0 .2 0 .4-.15.55M48.25 32a1.75 1.75 0 0 0 3 1.3M50 34v.8M47.65 29.9l4.55 4.55"/>
      <path class="volume-down-key" d="M30 50h2.8"/>
      <path class="volume-up-key" d="M67.2 50h2.8m-1.4-1.4v2.8"/>
      <path class="play-key" d="M48.05 67v3.1l2.55-1.55Zm3.4.07v2.95m1.15-2.95v2.95"/>
    </g>
    <g class="leds halos" fill="none" stroke-width="3.4" filter="url(#${id}-glow)"></g>
    <g class="leds segs" fill="none" stroke-width="1.8"></g>
  `;
  const halos = cover.querySelector(".halos"), segs = cover.querySelector(".segs");
  if (miniS1Speaker) {
    const ring = {cx:50, cy:50, r:47, opacity:0};
    return [[segs.appendChild(svg("circle", ring)), halos.appendChild(svg("circle", ring))]];
  }
  return Array.from({length: 12}, (_, led) => {
    const attrs = {href: "#" + id + "-segment", transform: "rotate(" + (15 + led * 30) + " 50 50)", opacity: 0};
    return [segs.appendChild(svg("use", attrs)), halos.appendChild(svg("use", attrs))];
  });
}
function cmccSL1Top(parent, scale) {
  const id = "cmcc-sl1-" + speakerDrawings++;
  const cover = parent.appendChild(svg("g", {class: "speaker-top cmcc-sl1-top",
    transform: "scale(" + scale + ") translate(-50 -50)"}));
  cover.innerHTML = `
    <defs>
      <radialGradient id="${id}-cap" cx="35%" cy="20%" r="85%">
        <stop stop-color="#fafafa"/><stop offset=".73" stop-color="#f2f2f1"/><stop offset="1" stop-color="#e5e5e4"/>
      </radialGradient>
      <linearGradient id="${id}-keys" x2=".2" y2="1">
        <stop stop-color="#f8f7f3"/><stop offset="1" stop-color="#efeee9"/>
      </linearGradient>
      <linearGradient id="${id}-bevel" x1=".35" y1="0" x2=".6" y2="1">
        <stop stop-color="#fbfbfb"/><stop offset=".35" stop-color="#f1f2f2"/><stop offset="1" stop-color="#d9dcdd"/>
      </linearGradient>
      <linearGradient id="${id}-reflection">
        <stop stop-color="white" stop-opacity="0"/><stop offset=".25" stop-color="white"/>
        <stop offset=".66" stop-color="white" stop-opacity=".85"/><stop offset="1" stop-color="white" stop-opacity="0"/>
      </linearGradient>
      <filter id="${id}-glow" filterUnits="userSpaceOnUse" x="40" y="88" width="20" height="12">
        <feGaussianBlur stdDeviation="1.3"/>
      </filter>
    </defs>
    <circle cx="50" cy="50" r="49.6" fill="url(#${id}-cap)" stroke="#c9cbca" stroke-width=".6"/>
    <path d="M27 74Q15 67 15 48a35 35 0 0 1 70 0q0 15-10 26Z"
      fill="url(#${id}-keys)" stroke="#d4d4ce" stroke-width=".65"/>
    <g fill="#373732">
      <circle class="mic-hole" cx="29" cy="15" r=".86"/><circle class="mic-hole" cx="70" cy="15" r=".86"/>
      <circle class="mic-hole" cx="8" cy="48" r=".86"/><circle class="mic-hole" cx="92" cy="48" r=".86"/>
      <circle class="mic-hole" cx="29" cy="85" r=".86"/><circle class="mic-hole" cx="72" cy="85" r=".86"/>
    </g>
    <g fill="none" stroke="#777873" stroke-width=".8" stroke-linecap="round" stroke-linejoin="round">
      <path class="mute-key" d="M49 23v-1.7a1 1 0 0 1 2 0v2a1 1 0 0 1-.2.6M48.2 23a1.8 1.8 0 0 0 3.2 1.2M50 25v.8m-1.2 0h2.4m-3.4-5.5 4.3 5"/>
      <path class="volume-down-key" d="M22.5 48h4"/><path class="volume-up-key" d="M74 48h4m-2-2v4"/>
      <path class="play-key" d="M49 63.3v3.4l2.6-1.7Z"/>
    </g>
    <path class="indicator-bevel" d="M18.6 88.1Q50 88.4 81.4 88.1A49.4 49.4 0 0 1 18.6 88.1Z"
      fill="url(#${id}-bevel)"/>
    <path d="M19.6 88.3Q34 88.8 60 88.5Q49 90.3 29 89.6Q23 89.3 19.6 88.3Z"
      fill="url(#${id}-reflection)"/>
    <path d="M47 94h6" stroke="#899196" stroke-width="2.1" stroke-linecap="round"/>
  `;
  const line = {d:"M47 94h6", fill:"none", "stroke-linecap":"round", opacity:0};
  const glow = cover.appendChild(svg("path", {...line, "stroke-width":3, filter:"url(#" + id + "-glow)"}));
  const led = cover.appendChild(svg("path", {...line, "stroke-width":2}));
  return [[led, glow]];
}
if (sl1Speaker) speakerTop = cmccSL1Top;
if (s1Speaker || miniS1Speaker) speakerTop = cmccS1Top;

let sl1FactoryIdle = true;
function paintSL1Indicator(nodes, rgb) {
  const peak = Math.max(...rgb);
  // The SL1 diffuser looks pale blue at its factory idle PWM (28 on each channel).
  const factoryIdle = sl1Speaker && sl1FactoryIdle && peak > 0 && peak <= 28 && rgb.every(v => v === peak);
  const hue = factoryIdle ? "#80caff" : peak ? "rgb(" + rgb.map(v => Math.round(v * 255 / peak)).join(",") + ")" : "transparent";
  const alpha = factoryIdle ? .85 * Math.pow(peak / 28, .45) : Math.pow(peak / 255, .45);
  for (const [led, glow] of nodes) {
    led.style.stroke = glow.style.stroke = hue;
    led.style.opacity = alpha;
    glow.style.opacity = alpha * .8;
    if (led.firstElementChild) led.firstElementChild.textContent = "LED · RGB " + rgb.join(", ");
  }
}
let liveRingFrame, liveRingFrameAt = -Infinity;
if (sl1Speaker) renderRing = frame => paintSL1Indicator(leds, frame[0] || [0, 0, 0]);
function hasSpeakerTrims(panel) {
  return !!panel?.hz?.length && panel.hz.length === panel.halfDB?.length;
}
async function playTrack(id) {
  if ((await snapshot()).panel?.track) {
    await boardRequest("stop", {});
    for (let i = 0; i < 24; i++) {
      if (!(await boardRequest("state")).panel?.track) break;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
  }
  return boardRequest("play", { id });
}
async function boardStats() {
  const revision = tuningRevision, clockRevision = alarmRevision;
  const [s, metrics] = await Promise.all([
    snapshot(),
    boardRequest("telemetry", {}),
  ]);
  const speakerTuning = s.userEQ;
  if (s.alarms && !alarmBusy && alarmRevision === clockRevision) renderAlarms(s.alarms);
  showReportAccess();
  if (revision === tuningRevision && !tuningWrites) renderSpeakerTuning(speakerTuning);
  if (miniS1Speaker) {
    $("mini-temp-unavailable").hidden = metrics.temps.length > 0;
  }
  if (s1Speaker) {
    const cpu = metrics.cpu;
    setText("s1-clock-max", cpu.hardware_max_khz == null ? DASH : cpu.hardware_max_khz / 1000 + " MHz");
    setText("s1-clock-rate", cpu.rate_limit_us == null ? DASH : cpu.rate_limit_us / 1000 + " ms");
    setText("s1-clock-count", cpu.transitions?.toLocaleString() ?? DASH);
    setText("s1-reset", metrics.reset_reason || DASH);
  }
  if (sharedRing) {
    $("temps").closest(".card").hidden = !miniS1Speaker && !metrics.temps.length;
    $("rails").closest(".card").hidden = !metrics.rails?.some(rail => rail.source !== "nominal");
    for (const [id, visible] of [
      ["cpu-freq", metrics.cpu.freq_khz.some(value => value != null)],
      ["cpu-max", metrics.cpu.max_khz != null],
      ["cpu-gov", !!metrics.cpu.governor],
      ["light-vis", false],
      ["light-ir", false],
    ]) {
      $(id).hidden = $(id).previousElementSibling.hidden = !visible;
    }
  }
  renderPairPrompt(s.btPair);
  const rgb = s.ringRGB || s.panel?.rgb;
  if (sl1Speaker && rgb) sl1FactoryIdle = rgb.every(v => v === 28);
  if (rgb && document.activeElement !== boardColor)
    boardColor.value = "#" + rgb.map((n) => n.toString(16).padStart(2, "0")).join("");
  const micMuted = s.audio?.micMuted ?? s.panel?.muted;
  if (micMuted != null) {
    boardMic.textContent = t(micMuted ? "cmcc.unmuteMic" : "cmcc.muteMic");
    boardMic.setAttribute("aria-pressed", String(micMuted));
  }
  boardColor.disabled = !rgb;
  boardMic.disabled = micBusy || !isAdmin() || micMuted == null || s.mic === "absent";
  const p = s.panel;
  return {
    ...metrics,
    setupAP: s.setupAP,
    setupBLE: s.setupBLE,
    model: s.model,
    release: s.release,
    version: s.version || s.release?.replace(/^CMCC Speaker OS\s+/, "").replace(/ \(dev\)$/, ""),
    kernel: s.kernel,
    uptime: s.uptime,
    volume: s.audio ? { percent: s.audio.percent, muted: s.audio.mediaMuted }
      : p && { percent: p.sliderPercent, muted: p.mediaMuted },
    dsp: hasSpeakerTrims(speakerTuning),
    player: playerState(s),
    mic_muted: micMuted,
    mic: s.mic,
    media: s.media,
    ring: (sl1Speaker || miniS1Speaker) && performance.now() - liveRingFrameAt < 2000
      ? liveRingFrame : s.ringLights || [s.led.map(Number)],
    rails: metrics.rails || [],
  };
}
async function boardNetwork() {
  const [s, b, station] = await Promise.all([
    snapshot(),
    boardRequest("bt-info", {}),
    boardRequest("station", {}),
  ]);
  const link = station.link;
  const number = (text) =>
    text && Number.isFinite(parseFloat(text)) ? parseFloat(text) : null;
  return {
    wifi: {
      state: s.wifi === "COMPLETED" ? "connected" : "disconnected",
      ssid: s.ssid,
      configured: station.saved || null,
      powered: station.enabled,
      controllable: station.controllable,
      freq: number(link.freq),
      signal: number(link.signal),
      bitrate: number(link["tx bitrate"]),
      mac: station.mac,
      ipv4: station.ipv4,
      ipv6: station.ipv6,
    },
    media: s.media,
    bluetooth: {
      present: s.bt,
      powered: s.btUp,
      name: b.name || b.saved,
      address: b.address,
      speaker: s.btSink && s.btUp,
      pairing: s.btPair.open,
    },
  };
}
const unsupported = () =>
  lang === "zh" ? "当前设备不支持此功能" : "Not available on this speaker";
api = async function (query, post) {
  const params = new URLSearchParams(query),
    [key, value] = params.entries().next().value;
  if (post) expires = 0;
  if (player.source && ["prev", "next", "pause", "resume", "stop", "seek"].includes(key)) {
    return boardRequest("music/control", {action: key, offset: Math.floor(Number(value))});
  }
  switch (key) {
    case "setup":
      return boardRequest("session");
    case "login":
      return boardRequest("login", { password: post.body });
    case "logout":
      return boardRequest("logout", {});
    case "reboot":
      if (sharedVoice) return boardRequest("reboot", {});
      throw new ApiError(unsupported());
    case "auth_set": {
      const [scope, kind, current, password] = post.body.split("\n");
      if (!["off", "all", "wifi"].includes(scope)) throw new ApiError(unsupported());
      if (password && new TextEncoder().encode(password).length > 100)
        throw new ApiError("Maximum 100 bytes");
      if (current) await boardRequest("login", { password: current });
      await boardRequest("set-auth", { name: scope, password });
      if (scope !== "off" && (password || current))
        await boardRequest("login", { password: password || current });
      return true;
    }
    case "stats":
      return boardStats();
    case "network":
      return boardNetwork();
    case "songs": {
      const s = await snapshot();
      return {
        songs: s.songs.map((p) => ({
          id: p.ID,
          title: p.Title,
          bytes: p.Bytes,
          duration: p.Seconds,
        })),
        limit_bytes: s.quota,
        used_bytes: s.used,
      };
    }
    case "player":
      return playerState(await snapshot());
    case "play":
      return playTrack(value);
    case "prev":
    case "next": {
      const s = await snapshot(),
        ids = s.songs.map((song) => song.ID);
      if (!ids.length) throw new ApiError(t("pl.empty"));
      const i = ids.indexOf(s.panel?.track);
      return playTrack(
        ids[
          (Math.max(0, i) + (key === "prev" ? -1 : 1) + ids.length) % ids.length
        ],
      );
    }
    case "stop":
      return boardRequest("stop", {});
    case "delete":
      return boardRequest("remove", { id: value });
    case "seek":
      return boardRequest("seek", { value: Math.floor(Number(value)) });
    case "pause":
    case "resume":
      return boardRequest("pause", { value: key === "pause" ? 1 : 0 });
    case "mute":
      return boardRequest("media-mute", { value: Number(value) });
    case "volume":
      return boardRequest("volume-percent", { value: Number(value) });
    case "bt_devices":
      return { devices: await boardRequest("bt-devices", {}) };
    case "bt_forget":
      return boardRequest("bt-forget", { id: value });
    case "bt_power":
      return boardRequest("bt-power", { value: value === "on" ? 1 : 0 }, 16000);
    case "bt_pair":
      return boardRequest(value === "stop" ? "bt-pair-stop" : "bt-pair", {});
    case "bt_scan": {
      const result = await boardRequest("bt-scan", {}, 18000);
      return {
        devices: result.map((s) => {
          const [address, ...name] = s.split(/\s+/);
          return { address, name: name.join(" "), type: "BR/EDR" };
        }),
      };
    }
    case "wifi_scan":
      expires = 0;
      return { networks: await boardRequest("wifi-networks", {}, 40000) };
    case "wifi_connect": {
      const [name, password] = post.body.split("\n");
      const join = await boardRequest("wifi-join", { name, password }, 55000);
      showWifiResult(join, $(view === "setup" ? "wz-wifi-form" : "wifi-form"), lang);
      return join;
    }
    case "wifi_forget":
      return boardRequest("wifi-forget", { name: wifi?.configured });
    case "enable":
    case "disable":
      if (sharedRing && ["ring", "bootanim"].includes(value) || sharedVoice && value === "visualizer")
        return boardRequest("set-ring", {id:value, name:key === "enable" ? "on" : "off"});
      if (value === "wifi")
        return boardRequest("wifi-radio", { value: key === "enable" ? 1 : 0 });
      if (value === "airplay" || value === "dlna")
        return boardRequest("set-receiver", {id:value + ".enabled", name:key === "enable" ? "on" : "off"}, 18000);
      throw new ApiError(unsupported());
    case "services": {
      const [station, prefs] = await Promise.all([boardRequest("station", {}), boardRequest("receiver-settings", {})]);
      const services = [];
      if (station.controllable) services.push({name:"wifi", group:"core", description:"Wi-Fi radio", enabled:station.enabled});
      for (const key of ["airplay", "dlna"]) {
        if (prefs[key + "Installed"] === false) continue;
        services.push({name:key, group:"media", description:key, enabled:prefs[key + ".enabled"] === "on"});
      }
      if (sharedRing) {
        const ring = await boardRequest("ring-settings");
        const features = [["ring", ring.enabled], ["bootanim", ring.boot]];
        if (sharedVoice) features.push(["visualizer", ring.visualizer]);
        for (const [name, enabled] of features)
          services.push({name, group:"speaker", enabled});
      }
      return {services};
    }
    case "settings": {
      const [bt, prefs] = await Promise.all([boardRequest("bt-info", {}), boardRequest("receiver-settings", {})]);
      const settings = [{feature:"bluetooth",key:"name",value:bt.saved,default:prefs.defaults["bluetooth.name"],allowed:"label",description:"Bluetooth name"}];
      for (const [name, fallback] of Object.entries(castDefaults)) {
        const [feature, key] = name.split(".");
        if (prefs[feature + "Installed"] === false) continue;
        settings.push({feature, key, value:prefs[name], default:feature === "ntp" ? fallback : prefs.defaults[name] || fallback,
          allowed:feature === "ntp" ? "hostname" : "label", description:""});
      }
      if (sharedRing) {
        const ring = await boardRequest("ring-settings");
        const controls = [
          ["ring", "brightness", String(ring.brightness), "100", "0-100"],
          ["ring", "standby", ring.standby ? "on" : "off", "on", "on|off"],
        ];
        controls.push(["volume", "ring", ring.volume ? "on" : "off", "on", "on|off"]);
        if (miniS1Speaker && ring.balance) {
          ["red", "green", "blue"].forEach((key, i) =>
            controls.push(["ring", key, String(ring.balance[i]), "100", "0-100"]));
        }
        if (sharedVoice) controls.push(["visualizer", "style", ring.style, "level", "level|spectrum"]);
        for (const [feature, key, value, fallback, allowed] of controls)
          settings.push({feature, key, value, default:fallback, allowed});
      }
      return {settings};
    }
    case "set":
    case "unset":
      if (key === "unset" && ["bluetooth.name", "airplay.name", "dlna.name"].includes(value)) {
        const prefs = await boardRequest("receiver-settings", {});
        return value === "bluetooth.name" ? boardRequest("bt-name", {name:prefs.defaults[value]})
          : boardRequest("set-receiver", {id:value, name:prefs.defaults[value]}, 18000);
      }
      if (sharedRing && Object.hasOwn(speakerRingDefaults, value))
        return boardRequest("set-ring", {id:value, name:key === "set" ? post.body : speakerRingDefaults[value]});
      if (value === "bluetooth.name")
        return boardRequest("bt-name", {name:key === "set" ? post.body : document.title});
      if (Object.hasOwn(castDefaults,value))
        return boardRequest("set-receiver", {id:value, name:key === "set" ? post.body : castDefaults[value]}, 18000);
      break;
    case "pending":
      return { pending: [] };
    case "voice":
      if (sharedVoice || miniS1Speaker) {
        const board = await boardRequest("voice");
        const available = board.phase !== "offline" && board.phase !== "muted";
        return {
          board, voice: available ? {doa: board.direction == null ? null : Math.round(board.direction) % 360} : null,
          wake: null, stt: null, tts: null, assistant: null,
        };
      }
      return { voice: null, wake: null, stt: null, tts: null, assistant: null };
    case "procs":
    case "system":
    case "log":
      if (s1Speaker && key === "log" && value === "previous") {
        const text = await boardRequest("diag", {name: "previous"}, 15000);
        return {text: text || null};
      }
      if (key === "log" && value && value !== "current")
        throw new ApiError(unsupported());
      return {
        text: await boardRequest("diag", {
          name: key === "system" ? "sysinfo" : key,
        }),
      };
    case "ls":
      return {
        path: value,
        entries: await boardRequest("directory", { name: value }),
      };
  }
  throw new ApiError(unsupported());
};
btRow = function (d) {
  const li = el("li");
  li.append(
    stack(
      d.name || t("bt.noName"),
      el("span", "num", d.address),
      el("span", "pill", d.type),
    ),
  );
  return li;
};

const pairBox = el("div", "stack");
pairBox.hidden = true;
pairBox.setAttribute("aria-live", "polite");
const pairLabel = el("p"),
  pairInput = el("input"),
  pairActions = el("div", "bar");
pairInput.autocomplete = "off";
pairInput.setAttribute("aria-label", "Pairing code");
let currentPrompt;
for (const [label, yes] of [
  ["cmcc.accept", 1],
  ["cmcc.decline", 0],
]) {
  const b = el("button");
  b.dataset.i18n = label;
  b.onclick = async () => {
    try {
      await boardRequest("bt-answer", {
        id: currentPrompt.ID,
        value: yes,
        password: pairInput.value,
      });
      pairBox.hidden = true;
    } catch (e) {
      toast(e.message);
    }
  };
  pairActions.append(b);
}
pairBox.append(pairLabel, pairInput, pairActions);
$("bt-paired").before(pairBox);
function renderPairPrompt(pair) {
  const p = pair?.prompt;
  if (p?.ID !== currentPrompt?.ID) pairInput.value = "";
  currentPrompt = p;
  pairBox.hidden = !p?.ID;
  if (pairBox.hidden) return;
  pairInput.hidden = !["pin", "passkey"].includes(p.Kind);
  pairLabel.textContent = [
    p.Device,
    p.Code,
    pairInput.hidden ? t("cmcc.compare") : t("cmcc.enter"),
  ]
    .filter(Boolean)
    .join(" · ");
}

const boardMic = el("button"),
  boardColor = el("input");
boardColor.type = "color";
boardColor.id = "cmcc-colour";
const colourLabel = el("label");
colourLabel.htmlFor = boardColor.id;
colourLabel.dataset.i18n = "cmcc.led";
const colours = el("div", "bar");
colours.append(colourLabel, boardColor);
$("lr-mic").closest(".card").append(colours);
const microphones = el("div", "bar");
microphones.append(boardMic);
$("vc-listen").append(microphones);
let micBusy=false;
boardMic.onclick = async () => {
  if (micBusy) return;
  micBusy = boardMic.disabled = true;
  micTile.setAttribute("aria-disabled", "true");
  try {
    const s = await boardRequest("state");
    await boardRequest("mic", { value: (s.audio?.micMuted ?? s.panel?.muted) ? 0 : 1 });
    expires = 0;
  } catch (e) {
    toast(e.message);
  } finally {
    micBusy = false;
    await refreshStats();
  }
};
boardColor.onchange = async () => {
  try {
    await boardRequest("rgb", {
      rgb: boardColor.value
        .slice(1)
        .match(/../g)
        .map((x) => parseInt(x, 16)),
    });
    expires = 0;
  } catch (e) {
    toast(e.message);
  }
};
exportData = async function () {
  try {
    const p = (await boardRequest("state")).panel;
    const backup = {
      device: document.title,
      version: 2,
      level: p.percent,
      rgb: p.rgb,
    };
    const url = URL.createObjectURL(
      new Blob([JSON.stringify(backup, null, 2)], { type: "application/json" }),
    );
    const a = el("a");
    a.download = "cmcc-panel.json";
    a.href = url;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 3000);
  } catch (e) {
    toast(e.message);
  }
};
importData = async function (file) {
  try {
    if (file.size > 1024) throw new Error("Invalid speaker backup");
    const b = JSON.parse(await file.text());
    if (
      b.device !== document.title ||
      ![1, 2].includes(b.version) ||
      !Number.isInteger(b.level) ||
      b.level < 0 ||
      b.level > (b.version === 1 ? 11 : 100) ||
      !Array.isArray(b.rgb) ||
      b.rgb.length !== 3 ||
      !b.rgb.every((n) => Number.isInteger(n) && n >= 0 && n <= 255)
    )
      throw new Error("Invalid speaker backup");
    if (!(await ask(t("bk.restore"), file.name, t("com.save")))) return;
    await boardRequest(b.version === 1 ? "volume" : "volume-percent", { value: b.level });
    await boardRequest("rgb", { rgb: b.rgb });
    expires = 0;
    toast(t("com.saved"), true);
  } catch (e) {
    toast(e.message);
  }
};
function unavailableCard(card) {
  if (!card || card.dataset.cmccPending) return;
  card.dataset.cmccPending = "1";
  const badge = el("span", "pill", t("cmcc.pending"));
  badge.dataset.i18n = "cmcc.pending";
  (card.querySelector(".ch") || card).append(badge);
  for (const control of card.querySelectorAll(
    "button,input,select,textarea, a.btn",
  )) {
    control.disabled = true;
    control.inert = true;
  }
}

let firmwareUploadBusy = false;

async function refreshFirmware() {
  const button = $("cmcc-firmware-refresh");
  if (button.disabled) return;
  button.disabled = true;
  setText("cmcc-firmware-error", "");
  try {
    const status = await boardRequest("firmware-status", undefined, 30000);
    setText("cmcc-firmware-kernel", status.kernel || DASH);
    setText("cmcc-firmware-boot", t("cmcc.speaker.firmware." + status.bootMode) + (status.slot ? " · " + status.slot : ""));
    for (const name of ["boot", "system", "data"])
      setText("cmcc-firmware-" + name + "-size", fmtBytes(status.partitions[name]));
    setText("cmcc-firmware-settings", t(status.settingsPersistent ? "cmcc.speaker.firmware.data" : "cmcc.speaker.firmware.temporary"));
    if (!firmwareUploadBusy) {
      const uploadReady = status.upgrade?.installReady || (miniS1Speaker && !status.upgrade?.recoveryRequired);
      $("cmcc-firmware-file").disabled = !uploadReady;
      $("cmcc-firmware-check").disabled = !uploadReady || !$("cmcc-firmware-file").files.length;
    }
    setText("cmcc-firmware-current", status.upgrade?.installedVersion || DASH);
    const migration = status.upgrade?.recoveryMigration;
    const recover = $("cmcc-firmware-recovery");
    recover.hidden = migration !== "pending";
    recover.disabled = !auth?.reports || firmwareUploadBusy;
    $("cmcc-firmware-check-form").hidden = !!migration && migration !== "ready";
    const installNote = migration === "pending" ? (auth?.reports ? "migration" : "migrationLogin") :
      migration === "blocked" ? "migrationBlocked" : migration === "busy" ? "migrating" :
      migration === "ready" && status.upgrade?.installReady ? "migrated" : status.upgrade?.recoveryRequired ? "recoveryRequired" :
      status.upgrade?.installReady ? (miniS1Speaker ? "miniCanInstall" : "canInstall") : miniS1Speaker ? "miniVerifyOnly" : "install";
    setText("cmcc-firmware-install-note", [t("cmcc.speaker.firmware." + installNote), status.upgrade?.reason].filter(Boolean).join(" "));
  } catch {
    setText("cmcc-firmware-error", t("cmcc.speaker.firmware.unavailable"));
  } finally {
    button.disabled = false;
  }
}
const initialConfig = renderConfig;
renderConfig = function (services, settings) {
  initialConfig(services, settings);
  for (const id of [
    "view-home",
    "view-voice",
    "view-sound",
    "view-ring",
    "view-wifi",
    "view-security",
  ]) {
    for (const card of $(id).querySelectorAll(".card[data-optional]")) {
      if (card.querySelector("[data-switch] > .sw, [data-rows] > li")) continue;
      if (id === "view-sound" || (sharedVoice && id === "view-ring")) {
        card.hidden = true;
        continue;
      }
      card.hidden = false;
      unavailableCard(card);
    }
  }
};
// Report a failed device query distinctly from a successfully empty list.
refreshPaired = async function () {
  try {
    const { devices } = await api("bt_devices");
    phones = devices;
    renderTiles();
    const list = $("bt-paired"),
      signature = JSON.stringify([lang, devices]);
    if (list.dataset.devices === signature) return;
    list.dataset.devices = signature;
    const rows = devices.map((p) => {
      const li = el("li"),
        forget = el("button", "ghost danger", t("bt.forget"));
      confirmClick(forget, "com.really", async () => {
        if (await command("bt_forget=" + p.address)) await refreshPaired();
      });
      li.append(
        stack(
          p.name || t("bt.noName"),
          el("span", "num", p.address),
          el(
            "span",
            p.connected ? "pill on" : "pill",
            t(p.connected ? "bt.connected" : "bt.pairedOne"),
          ),
        ),
        forget,
      );
      return li;
    });
    list.replaceChildren(
      ...(rows.length ? rows : [el("li", "empty", t("bt.noPhone"))]),
    );
  } catch (e) {
    delete $("bt-paired").dataset.devices;
    $("bt-paired").replaceChildren(el("li", "empty", e.message));
  }
};
const oldNetwork = renderNetwork;
renderNetwork = function (n) {
  if (!n.bluetooth.speaker) delete $("bt-paired").dataset.devices;
  oldNetwork(n);
  setText("wifi-mac", n.wifi.mac || DASH);
  renderReceivers(n.media);
  const w = n.wifi,
    sw = document.querySelector('[data-switch="wifi"] .sw');
  if (sw) {
    sw.disabled = !isAdmin() || !w.controllable;
    sw.setAttribute("aria-checked", String(w.powered));
  }
  $("wifi-forget").disabled = !isAdmin() || !w.configured;
  $("wifi-other").disabled = !isAdmin() || !w.powered;
  $("wifi-scan").disabled = !isAdmin() || !w.powered;
};
const boardStrings = {
  "wf.lead": "The wireless network used by the speaker.",
  "wf.note":
    "The speaker saves the WPA2-Personal network after connecting.",
  "wf.forgotten": "Network forgotten.",
  "wf.airplay": "AirPlay receiver",
  "wf.airplayNote": "",
  "cmcc.accept": "Confirm pairing",
  "cmcc.decline": "Decline",
  "cmcc.enter": "Enter the code shown on your phone",
  "cmcc.compare": "Confirm on both devices",
  "cmcc.pending": "Not available on this speaker",
  "cmcc.muteMic": "Mute microphones",
  "cmcc.unmuteMic": "Unmute microphones",
  "login.note": "Enter the PIN or password configured for this speaker.",
  "cmcc.backup": "Back up or restore speaker settings",
  "cmcc.mics": "Six-microphone array and mute",
  "cmcc.led": "Set the idle LED colour",
  "bt.note":
    "Select this speaker on your phone and confirm the pairing request here.",
  "bt.lead": "Phones play music on the speaker over Bluetooth.",
  "lr.red": "The SL1 has one RGB status LED.",
};
Object.assign(STRINGS.en, boardStrings);
Object.assign(STRINGS.de, {
  "bt.note": "Den Lautsprecher am Telefon auswählen und die Kopplung hier bestätigen.",
  "bt.lead": "Musik vom Telefon über den Lautsprecher abspielen.",
  "lr.red": "Der Lautsprecher hat eine RGB-Status-LED.",
});
STRINGS.zh = {
  "wf.lead": "音箱当前使用的无线网络。",
  "wf.note":
    "连接成功后音箱会保存网络。切换 Wi‑Fi 时，当前无线连接会断开。",
  "wf.radio": "Wi-Fi 无线开关",
  "wf.band": "频段",
  "wf.rate": "链路速率",
  "wf.saved": "已配置网络",
  "wf.forgotten": "已忘记网络。",
  "wf.airplay": "AirPlay 接收器。",
  "wf.airplayNote": "",
  "wf.forget": "忘记网络",
  "wf.other": "其他网络…",
  "wf.forgetAsk": "确认忘记？",
  "cmcc.accept": "确认配对",
  "cmcc.decline": "拒绝",
  "cmcc.enter": "输入手机显示的配对码",
  "cmcc.compare": "请在两端核对并确认",
  "cmcc.pending": "暂不可用",
  "cmcc.muteMic": "麦克风静音",
  "cmcc.unmuteMic": "解除麦克风静音",
  "login.note": "请输入设备的管理密码。",
  "cmcc.backup": "备份或恢复 音箱设置",
  "cmcc.mics": "六麦阵列与麦克风静音",
  "cmcc.led": "设置待机灯色",
  "bt.note": "在手机上选择上方的蓝牙名称，并在这里确认配对请求。",
  "bt.lead": "用手机连接音箱，即可通过蓝牙播放音乐。",
  "bt.radio": "蓝牙控制器",
  "bt.addr": "地址",
  "bt.speaker": "音箱",
  "bt.paired": "已配对手机",
  "bt.ready": "就绪",
  "bt.pairing": "配对模式",
  "bt.stopPairing": "结束配对",
  "bt.pairOn": "已开启配对模式",
  "bt.connected": "已连接",
  "bt.pairedOne": "已配对",
  "bt.forget": "忘记设备",
  "bt.noPhone": "还没有已配对的手机",
  "bt.nearby": "附近设备",
  "bt.nearbyNote": "扫描附近可发现的蓝牙设备。",
  "bt.speakerOff": "未就绪",
  "feature.bluetooth": "蓝牙音箱",
  "dev.name": "设备名称",
  "dev.name:help": "手机扫描时显示的蓝牙名称。",
  "lr.red": "音箱有一颗 RGB 状态灯。",
  theme: "主题 · {0}",
  "theme.auto": "自动",
  "theme.light": "浅色",
  "theme.dark": "深色",
  "nav.home": "智能家居",
  "nav.speaker": "音箱",
  "nav.connections": "连接",
  "nav.device": "设备",
  "nav.menu": "菜单",
  "nav.more": "更多",
  "nav.voice": "语音",
  "nav.sound": "声音",
  "nav.music": "音乐",
  "nav.overview": "概览",
  "nav.ring": "指示灯",
  "nav.wifi": "Wi-Fi",
  "nav.security": "安全",
  "nav.storage": "备份与存储",
  "nav.debug": "诊断",
  "nav.files": "文件",
  "nav.close": "关闭菜单",
  "com.on": "已开启",
  "com.off": "已关闭",
  "com.online": "在线",
  "com.offline": "离线",
  "com.cancel": "取消",
  "com.close": "关闭",
  "com.logout": "退出登录",
  "com.save": "保存",
  "com.scan": "扫描",
  "com.really": "确认？",
  "com.refresh": "刷新",
  "com.download": "下载",
  "com.saved": "已保存",
  "dbg.lead": "内核日志、进程、分区和硬件状态。",
  "dbg.current": "本次启动",
  "dbg.logAria": "日志来源",
  "dbg.log": "内核日志",
  "dbg.hw": "硬件",
  "dbg.procs": "进程",
  "dbg.storage": "存储",
  "dbg.storageTitle": "分区和内核模块",
  "dbg.follow": "自动刷新",
  "dbg.filter": "筛选日志",
  "ov.uptime": "运行时间",
  "feature.assistant": "语音助手",
  "mu.library": "音乐库",
  "pl.empty": "音乐库为空",
  "com.connecting": "连接中…",
  "ov.lead": "音箱的当前状态。",
  "ov.live": "已开启",
  "ov.muted": "已静音",
  "sys.about": "关于设备",
  "sys.release": "系统版本",
  "bk.title": "设置备份",
  "wz.setup": "设置向导",
  "wf.network": "无线网络",
  "wf.connected": "已连接",
  "wf.notConnected": "未连接",
  "sh.lead": "智能家居无线连接。",
  "vc.lead": "麦克风与语音助手。",
  "snd.lead": "播放音量与扬声器设置。",
  "login.cred": "PIN 或密码",
  "login.go": "登录",
  "login.pin": "PIN 码",
  "login.password": "密码",
};
for (const group of document.querySelectorAll(".langsw")) {
  const b = el("button", "", "中文");
  b.type = "button";
  b.lang = b.dataset.lang = "zh";
  b.setAttribute("role", "radio");
  group.append(b);
}
const boardLanguage =
  localStorage.getItem("lang") ||
  localStorage.getItem("cmcc-language") ||
  navigator.language;
if (/^zh/i.test(boardLanguage)) lang = "zh";
for (const [selector, key, en, zh] of [
  [
    '#nav [data-view="bluetooth"], #view-bluetooth h2',
    "cmcc.bluetooth",
    "Bluetooth",
    "蓝牙",
  ],
  ["#view-bluetooth .kv dt:first-child", "cmcc.bluetooth", "Bluetooth", "蓝牙"],
  ["#view-bluetooth .kv dt:nth-of-type(2)", "cmcc.name", "Name", "名称"],
  [
    '#nav [data-view="system"], #view-system h2',
    "cmcc.system",
    "System",
    "系统",
  ],
]) {
  STRINGS.en[key] = en;
  STRINGS.zh[key] = zh;
  for (const node of document.querySelectorAll(selector)) {
    if (node.id || node.tagName === "DT" || node.tagName === "H2") {
      node.dataset.i18n = key;
      continue;
    }
    const text = [...node.childNodes].find(
      (n) => n.nodeType === Node.TEXT_NODE && n.textContent.trim(),
    );
    if (text) {
      const span = el("span", "", en);
      span.dataset.i18n = key;
      text.replaceWith(span);
    }
  }
}
$("model").textContent = document.title;
document.querySelector("#login .grad").textContent = document.title;
$("data-import").accept = ".json,application/json";
$("data-pick").disabled = false;
document.querySelector('#view-wifi [data-rows="name:device"]').dataset.rows =
  "airplay.name";
document.querySelector("#wifi-signal").previousElementSibling.dataset.i18n =
  "cmcc.signal";
STRINGS.en["cmcc.signal"] = "Signal";
STRINGS.zh["cmcc.signal"] = "信号强度";
const boardStyle = el("style");
boardStyle.textContent = `
#t-mic[aria-disabled="false"] { cursor: pointer; }
#cmcc-ssh-keys { width:100%; resize:vertical; color:inherit; background:var(--field);
  border:1px solid var(--field-line); border-radius:10px; padding:8px 10px; font:inherit; }
#view-wifi .cols { grid-template-columns:minmax(0,1fr); }
#view-wifi .cols > .col { display:contents; }
#view-wifi .card.first { order:-2; }
#view-wifi .card:has([data-switch="wifi"]) { order:-1; }
#beams .bt-bg[data-cmcc-voice-lit] { stroke: var(--voice); stroke-opacity: .7; }
.cmcc-mic-positions { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:6px; margin:8px 0; }
.cmcc-mic-positions button { text-align:left; }
.cmcc-mic-positions button[aria-pressed="true"] { border-color:var(--accent); background:var(--accent-soft); }
@media (min-width:1160px) {
  #view-bluetooth .cols {grid-template-columns:minmax(0,1fr)}
}
`;
document.head.append(boardStyle);
if (onSetupAP) {
  STRINGS.zh["wf.joining"] = "正在连接 {0}。热点将断开，连接失败时会重新出现。";
  STRINGS.en["wf.joining"] = "Joining {0}. The hotspot will disconnect and will return if the connection fails.";
  STRINGS.de["wf.joining"] = "Verbindung mit {0} läuft. Bei einem Fehler wird der Hotspot wieder aktiviert.";
  if (!location.hash) history.replaceState(null, "", "#wifi");
}
const micDetail = el("p", "muted");
const speakerRingDefaults = {"visualizer.style":"level", "ring.brightness":"100", "ring.standby":"on", "volume.ring":"on"};
if (sharedRing) {
  DEVICE_NAMES.push("dlna.name");
  SETUP.done.apply = () => { location.hash = "overview"; return false; };
  SETUP.name.ready = () => {
    const name = $("wz-name").value.trim();
    return confLoaded && name.length > 0 && !name.includes("%") && new TextEncoder().encode(name).length <= 48;
  };
  SETUP.name.why = () => t("wz.nameNote");
  const welcome = document.querySelector('#view-setup [data-step="welcome"]');
  for (const item of welcome.querySelectorAll("li")) {
    if (!["wz.stepAuth", "wz.stepWifi", "wz.stepName"].includes(item.dataset.i18n)) item.remove();
  }
  const baseOpenSetup = openSetup;
  openSetup = async function() {
    await baseOpenSetup();
    const names = DEVICE_NAMES.filter(name => name in conf).map(name => conf[name]);
    if (new Set(names).size > 1) setText("wz-name-both", names.join(" · "));
  };
  renderSummary = function() {
    const connected = wifi?.state === "connected";
    $("wz-summary").replaceChildren(
      statusRow(t("sec.login"), authOn() ? t("scope." + auth.auth) : t("wz.sumLoginNone"),
        t(authOn() ? "wz.protected" : "wz.open"), authOn() ? "on" : ""),
      statusRow(t("nav.wifi"), (connected ? [wifi.ssid, ...wifi.ipv4].join(" · ") : wifi?.configured) || t("wz.sumWifiNone"),
        t(connected ? "wf.connected" : "wz.skipped"), connected ? "on" : ""),
      statusRow(t("wz.name"), [...new Set(DEVICE_NAMES.map(name => conf[name]).filter(Boolean))].join(" · ") || DASH, "", ""),
    );
  };
  for (const [key, en, zh, de] of [
    ["sys.setupNote", "Set up Web access, Wi-Fi and the speaker name.", "配置网页登录、Wi‑Fi 和音箱名称。", "Webzugang, WLAN und Lautsprechername einrichten."],
    ["sys.setupAgain", "Open setup", "打开设置向导", "Einrichtung öffnen"],
    ["sys.restart", "Restart", "重启", "Neustart"],
    ["sys.reboot", "Restart", "重启", "Neu starten"],
    ["sys.restartNote", "Playback stops until the speaker is back.", "音箱恢复在线前，播放会中断。", "Die Wiedergabe stoppt bis zum Neustart."],
    ["sys.rebootQ", "Restart the speaker?", "重启音箱？", "Lautsprecher neu starten?"],
    ["sys.rebootText", "The page will reconnect when the speaker is back.", "音箱重新上线后，管理页会自动连接。", "Die Seite verbindet sich nach dem Neustart wieder."],
    ["com.restarting", "The speaker is restarting. The page will reconnect.", "音箱正在重启，管理页会自动连接。", "Der Lautsprecher startet neu. Die Seite verbindet sich wieder."],
    ["wz.setup", "Setup", "设置向导", "Einrichtung"],
    ["wz.intro", "Set up your speaker.", "配置你的音箱。", "Lautsprecher einrichten."],
    ["wz.stepAuth", "Protect the Web interface.", "设置网页登录。", "Webzugang schützen."],
    ["wz.stepWifi", "Connect the speaker to Wi-Fi.", "连接 Wi‑Fi。", "Lautsprecher mit WLAN verbinden."],
    ["wz.stepName", "Set the Bluetooth, DLNA and AirPlay name.", "设置蓝牙、DLNA 和 AirPlay 名称。", "Name für Bluetooth, DLNA und AirPlay festlegen."],
    ["wz.authText", "Use a PIN or password to protect Web access to the speaker.", "可以用 PIN 或密码保护 音箱管理页。", "Webzugang mit PIN oder Passwort schützen."],
    ["wz.authNote", "Login settings can be changed under Security.", "登录设置可在安全页面修改。", "Anmeldeeinstellungen unter Sicherheit ändern."],
    ["wz.nameText", "The name appears in Bluetooth, DLNA and AirPlay device lists.", "此名称会显示在蓝牙、DLNA 和 AirPlay 的设备列表中。", "Der Name erscheint in den Gerätelisten von Bluetooth, DLNA und AirPlay."],
    ["wz.nameNote", "Use up to 48 bytes and omit the percent sign.", "名称最多 48 字节，请避开百分号。", "Bis zu 48 Byte ohne Prozentzeichen."],
    ["wz.wifiNote", "Saved Wi-Fi settings are used at each startup.", "音箱开机会连接已保存的 Wi‑Fi。", "Gespeicherte WLAN-Einstellungen werden beim Start verwendet."],
  ]) {
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
    STRINGS.de[key] = de;
  }
  $("wz-name").placeholder = document.title.replace("CMCC-", "").replaceAll(" ", "-") + "-Speaker-XXXX";

}
if (sharedVoice || miniS1Speaker) {
  const security = $("view-security");
  $("auth-box").hidden = true;
  const webCard = security.querySelector('[data-switch="webui"]').closest(".card");
  const sshCard = $("ssh-card");
  webCard.removeAttribute("data-optional");
  sshCard.removeAttribute("data-optional");
  webCard.innerHTML = `
    <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-window"/></svg>
      <span data-i18n="feature.webui"></span></h3></div>
    <form id="cmcc-web-access" class="bar">
      <label for="cmcc-web-scope" data-i18n="cmcc.speaker.security.access"></label>
      <select id="cmcc-web-scope" disabled>
        <option value="any" data-i18n="cmcc.speaker.security.lan"></option>
        <option value="usb" data-i18n="cmcc.speaker.security.usb"></option>
      </select>
      <button class="pri" data-i18n="com.save" disabled></button>
    </form>
    <p class="muted" data-i18n="cmcc.speaker.security.http"></p>
    <p class="muted" id="cmcc-web-message" role="status"></p>`;
  sshCard.innerHTML = `
    <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-debug"/></svg>
      <span>Dropbear SSH</span></h3><span id="cmcc-ssh-state" class="pill">–</span></div>
    <p class="muted" data-i18n="cmcc.speaker.security.sshNote"></p>
    <form id="cmcc-ssh-access">
      <div class="bar">
        <label for="cmcc-ssh-mode" data-i18n="cmcc.speaker.security.access"></label>
        <select id="cmcc-ssh-mode" disabled>
          <option value="off" data-i18n="com.off"></option>
          <option value="usb" data-i18n="cmcc.speaker.security.usb"></option>
          <option value="any" data-i18n="cmcc.speaker.security.lan"></option>
        </select>
      </div>
      <div class="stack" id="cmcc-ssh-key-form" hidden>
        <label for="cmcc-ssh-keys" data-i18n="cmcc.speaker.security.keys"></label>
        <textarea id="cmcc-ssh-keys" rows="3" maxlength="14000" disabled autocomplete="off" autocapitalize="off" spellcheck="false"></textarea>
        <div class="bar"><button class="pri" data-i18n="com.save" disabled></button></div>
      </div>
    </form>
    <p id="cmcc-ssh-message" class="muted" role="status"></p>`;

  for (const [name, en, zh] of [
    ["access", "Access from", "访问范围"],
    ["lan", "USB and Wi-Fi", "USB 和 Wi‑Fi"],
    ["usb", "USB only", "仅 USB"],
    ["http", "Web management uses HTTP.", "网页管理使用 HTTP。"],
    ["sshNote", "Root access on port 22 with an SSH public key.", "通过 SSH 公钥登录 root，端口为 22。"],
    ["keys", "OpenSSH public keys, one per line", "OpenSSH 公钥，每行一条"],
    ["storage", "Persistent storage is required to save security settings.", "保存安全设置需要可用的持久存储。"],
    ["unavailable", "Could not read security settings.", "无法读取安全设置。"],
    ["sshUnavailable", "Dropbear is unavailable.", "Dropbear 尚不可用。"],
    ["notRunning", "Stopped", "未运行"],
  ]) {
    STRINGS.en["cmcc.speaker.security." + name] = en;
    STRINGS.zh["cmcc.speaker.security." + name] = zh;
  }
  Object.assign(STRINGS.zh, {
    "sec.lead": "管理网页登录、访问范围和 SSH。",
    "sec.login": "网页登录",
    "sec.loginNote": "可以用 PIN 或密码保护管理页。",
    "sec.open": "Wi‑Fi 可免登录访问 {0}",
    "feature.webui": "网页管理",
    "scope.off": "免登录",
    "scope.wifi": "仅 Wi‑Fi 要求登录",
    "scope.all": "Wi‑Fi 和 USB 均需登录",
    "auth.ask": "要求登录",
    "auth.all": "Wi‑Fi 和 USB",
    "auth.wifi": "仅 Wi‑Fi",
    "auth.off": "免登录",
    "auth.warnOff": "能访问管理页的人可以直接使用管理功能。",
    "auth.with": "登录方式",
    "auth.kindPin": "数字 PIN",
    "auth.kindPassword": "密码",
    "auth.warnPin": "网页登录通过 HTTP 传输。",
    "auth.again": "再次输入",
    "auth.pin": "PIN",
    "auth.password": "密码",
    "auth.newPin": "新 PIN",
    "auth.newPassword": "新密码",
    "auth.unchanged": "留空以保留当前设置",
    "auth.curPin": "当前 PIN",
    "auth.curPassword": "当前密码",
    "auth.pinRule": "请输入 6–64 位数字。",
    "auth.passwordRule": "请输入至少 10 个英文字母、数字或符号。",
    "auth.differ": "两次输入不一致。",
    "auth.needPin": "请输入 PIN。",
    "auth.needPassword": "请输入密码。",
    "auth.needAgain": "请再次输入。",
    "auth.needCurPin": "请输入当前 PIN。",
    "auth.needCurPassword": "请输入当前密码。",
    "auth.nothing": "尚未修改设置。",
    "pw.show": "显示输入内容",
  });
  STRINGS.en["sec.lead"] = "Manage Web login, network access and SSH.";
  STRINGS.en["sec.loginNote"] = "Use a PIN or password to protect the Web interface.";
  STRINGS.en["auth.warnOff"] = "Anyone who can reach the Web interface can use its controls.";
  STRINGS.en["auth.warnPin"] = "Web login is sent over HTTP.";
  STRINGS.de["sec.lead"] = "Web-Anmeldung, Netzwerkzugriff und SSH verwalten.";
  STRINGS.de["sec.loginNote"] = "Die Weboberfläche lässt sich mit einer PIN oder einem Passwort schützen.";
  STRINGS.de["auth.warnOff"] = "Wer die Weboberfläche erreicht, kann ihre Funktionen nutzen.";
  STRINGS.de["auth.warnPin"] = "Die Web-Anmeldung wird über HTTP übertragen.";

  const webForm = $("cmcc-web-access"), sshForm = $("cmcc-ssh-access");
  const webScope = $("cmcc-web-scope"), sshMode = $("cmcc-ssh-mode"), sshKeys = $("cmcc-ssh-keys");
  let securityState, securityBusy = false;
  const renderSecurityEdits = () => {
    const canEdit = !!securityState?.editable && !securityBusy;
    webScope.disabled = !canEdit;
    sshMode.disabled = sshKeys.disabled = !canEdit || !securityState.sshAvailable;
    webForm.querySelector("button").disabled = !canEdit || webScope.value === securityState.web;
    sshForm.querySelector("button").disabled = sshMode.disabled ||
      (sshMode.value === securityState.ssh && sshKeys.value.trim() === securityState.keys) ||
      (sshMode.value !== "off" && !sshKeys.value.trim());
  };
  const updateSecurity = (state) => {
    securityState = state;
    webScope.value = state.web;
    sshMode.value = state.ssh;
    sshKeys.value = state.keys;
    $("cmcc-ssh-key-form").hidden = !state.editable || !state.sshAvailable;
    const editMessage = state.editable ? "" : t("cmcc.speaker.security.storage");
    setText("cmcc-web-message", editMessage);
    setText("cmcc-ssh-message", state.sshAvailable ? editMessage : t("cmcc.speaker.security.sshUnavailable"));
    setPill("cmcc-ssh-state", t(state.sshRunning ? "com.on" : state.ssh === "off" ? "com.off" : "cmcc.speaker.security.notRunning"),
      state.sshRunning ? "on" : "");
    renderSecurityEdits();
    renderOpen();
  };
  let securityReading = false;
  async function refreshSecurity() {
    if (securityBusy || securityReading) return;
    securityReading = true;
    try {
      updateSecurity(await boardRequest("security"));
    } catch (err) {
      setText("cmcc-web-message", err.message || t("cmcc.speaker.security.unavailable"));
    } finally {
      securityReading = false;
    }
  }
  for (const [form, message, data] of [
    [webForm, "cmcc-web-message", () => ({web: webScope.value})],
    [sshForm, "cmcc-ssh-message", () => ({mode: sshMode.value, keys: sshKeys.value})],
  ]) {
    form.oninput = renderSecurityEdits;
    form.onsubmit = async (event) => {
      event.preventDefault();
      if (form.querySelector("button").disabled) return;
      const request = data();
      securityBusy = true;
      renderSecurityEdits();
      try {
        updateSecurity(await boardRequest("security", request, 12000));
        if (auth) auth.listen = securityState.web;
        setText(message, t("com.saved"));
      } catch (err) {
        setText(message, err.message || t("cmcc.speaker.security.unavailable"));
      } finally {
        securityBusy = false;
        renderSecurityEdits();
      }
    };
  }
  renderOpen = function () {
    const open = (securityState?.web ?? auth?.listen) === "any" && auth?.auth === "off";
    $("sec-open").hidden = !open;
    if (open) setText("sec-open", t("sec.open", [t("feature.webui")]));
  };
  const refreshBoardAuth = refreshAuth;
  refreshAuth = async function () {
    await refreshBoardAuth();
    if (view !== "security") return;
    $("auth-box").hidden = !auth?.manageLogin;
    $("auth-msg").dataset.i18n = "cmcc.speaker.security.storage";
    setText("auth-msg", t("cmcc.speaker.security.storage"));
    $("auth-msg").hidden = !!auth?.manageLogin;
    await refreshSecurity();
  };
}
if (sharedFirmware) {
  const updateCard = $("upd-card");
  for (const content of updateCard.children) content.hidden = true;
  const firmware = el("div");
  firmware.innerHTML = `
    <div class="ch">
      <h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-up"/></svg><span data-i18n="cmcc.speaker.firmware.title"></span></h3>
      <button id="cmcc-firmware-refresh" type="button" class="ghost" data-i18n="com.refresh"></button>
    </div>
    <dl class="kv">
      <dt data-i18n="cmcc.speaker.firmware.kernel"></dt><dd id="cmcc-firmware-kernel">–</dd>
      <dt data-i18n="cmcc.speaker.firmware.bootSource"></dt><dd id="cmcc-firmware-boot">–</dd>
      <dt data-i18n="cmcc.speaker.firmware.settings"></dt><dd id="cmcc-firmware-settings">–</dd>
      <dt data-i18n="cmcc.speaker.firmware.installed"></dt><dd id="cmcc-firmware-current">–</dd>
      <dt><code>${sl1Speaker ? "BOOTIMG1 / BOOTIMG2" : miniS1Speaker ? "kernel" : "boot"}</code></dt><dd id="cmcc-firmware-boot-size">–</dd>
      <dt><code>${sl1Speaker ? "ROOTFS1 / ROOTFS2" : "system"}</code></dt><dd id="cmcc-firmware-system-size">–</dd>
      <dt><code>${sl1Speaker ? "USRDATA" : miniS1Speaker ? "userdata" : "data"}</code></dt><dd id="cmcc-firmware-data-size">–</dd>
    </dl>
    <form id="cmcc-firmware-check-form" class="bar">
      <label for="cmcc-firmware-file" data-i18n="cmcc.speaker.firmware.file"></label>
      <input type="file" id="cmcc-firmware-file" accept=".tar.gz,.tgz" required disabled>
      <button id="cmcc-firmware-check" type="submit" class="pri" data-i18n="cmcc.speaker.firmware.check" disabled></button>
    </form>
    <progress id="cmcc-firmware-progress" max="100" value="0" hidden></progress>
    <p class="muted" id="cmcc-firmware-result" role="status"></p>
    <button id="cmcc-firmware-install" class="pri" type="button" data-i18n="cmcc.speaker.firmware.confirm" hidden></button>
    <p id="cmcc-firmware-install-note" class="note"></p>
    <button id="cmcc-firmware-recovery" type="button" class="pri" data-i18n="cmcc.speaker.firmware.migrate" hidden disabled></button>
    <p class="muted" id="cmcc-firmware-error" role="status"></p>
  `;
  updateCard.append(firmware);
  $("cmcc-firmware-refresh").onclick = refreshFirmware;
  const firmwareFile = $("cmcc-firmware-file");
  const firmwareCheck = $("cmcc-firmware-check");
  const firmwareProgress = $("cmcc-firmware-progress");
  const firmwareInstall = $("cmcc-firmware-install");
  const migrate = $("cmcc-firmware-recovery");
  migrate.onclick = async () => {
    if (firmwareUploadBusy || migrate.disabled || migrate.hidden ||
        !window.confirm(t("cmcc.speaker.firmware.migrationConfirm"))) return;
    firmwareUploadBusy = migrate.disabled = true;
    setText("cmcc-firmware-result", t("cmcc.speaker.firmware.migrating"));
    try {
      await boardRequest("firmware-recovery", {confirm: "CMCC-S1-REC-v3"}, 165000);
      setText("cmcc-firmware-result", t("cmcc.speaker.firmware.migrationRestart"));
    } catch (err) {
      firmwareUploadBusy = false;
      setText("cmcc-firmware-result", t("cmcc.speaker.firmware.migrationCheck") + " " + err.message);
    }
  };
  let stagedFirmware;
  firmwareInstall.onclick = async () => {
    if (!stagedFirmware) return;
    const confirmKey = stagedFirmware.usbRecovery ? "miniUSBConfirm" : "confirmText";
    if (!window.confirm(t("cmcc.speaker.firmware." + confirmKey, [stagedFirmware.package.version]) + "\n" + t("cmcc.speaker.firmware.trust"))) return;
    firmwareUploadBusy = true;
    firmwareInstall.disabled = firmwareFile.disabled = firmwareCheck.disabled = true;
    try {
      if (sl1Speaker) {
        const response = await fetch("/api/firmware-install?id=" + encodeURIComponent(stagedFirmware.id), {
          method: "POST", headers: {"Content-Type": "application/octet-stream", "X-CMCC-Request": "1"},
          body: firmwareFile.files[0],
        });
        if (!response.ok) throw new Error((await response.json()).error || response.statusText);
      } else {
        await boardRequest("firmware-install", {id: stagedFirmware.id}, 150000);
      }
      setText("cmcc-firmware-result", t(stagedFirmware.usbRecovery ? "cmcc.speaker.firmware.miniUSBRebooting" : "cmcc.speaker.firmware.rebooting"));
    } catch (err) {
      firmwareUploadBusy = false;
      firmwareInstall.disabled = firmwareFile.disabled = firmwareCheck.disabled = false;
      if (sl1Speaker) {
        firmwareInstall.hidden = true;
        stagedFirmware = undefined;
      }
      setText("cmcc-firmware-result", err.message || t("cmcc.speaker.firmware.uploadFailed"));
    }
  };
  firmwareFile.onchange = () => {
    stagedFirmware = undefined;
    firmwareInstall.hidden = true;
    firmwareCheck.disabled = !firmwareFile.files.length;
    setText("cmcc-firmware-result", "");
  };
  $("cmcc-firmware-check-form").onsubmit = (event) => {
    event.preventDefault();
    const file = firmwareFile.files[0];
    if (!file || firmwareCheck.disabled) return;
    firmwareUploadBusy = true;
    firmwareFile.disabled = firmwareCheck.disabled = true;
    firmwareInstall.hidden = true;
    stagedFirmware = undefined;
    firmwareProgress.hidden = false;
    firmwareProgress.value = 0;
    setText("cmcc-firmware-result", t("cmcc.speaker.firmware.uploading"));
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/firmware-stage");
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.setRequestHeader("X-CMCC-Request", "1");
    xhr.upload.onprogress = (progress) => {
      if (progress.lengthComputable) firmwareProgress.value = 100 * progress.loaded / progress.total;
    };
    xhr.upload.onload = () => setText("cmcc-firmware-result", t("cmcc.speaker.firmware.checking"));
    xhr.onerror = () => setText("cmcc-firmware-result", t("cmcc.speaker.firmware.uploadFailed"));
    xhr.responseType = "json";
    xhr.onload = () => {
      const result = xhr.response;
      if (xhr.status === 200 && result?.package?.model) {
        stagedFirmware = result;
        firmwareInstall.hidden = !result.installReady;
        const manifest = result.package;
        let message = "cmcc.speaker.firmware.staged";
        if (result.usbRecovery) message = "cmcc.speaker.firmware.miniUSBVerified";
        else if (miniS1Speaker && !result.installReady) message = "cmcc.speaker.firmware.miniVerified";
        setText("cmcc-firmware-result", t(message, [manifest.version, manifest.kernel]));
      } else {
        setText("cmcc-firmware-result", result?.error || t("cmcc.speaker.firmware.uploadFailed"));
      }
    };
    xhr.onloadend = () => {
      firmwareUploadBusy = false;
      firmwareProgress.hidden = true;
      firmwareFile.disabled = firmwareCheck.disabled = false;
    };
    xhr.send(file);
  };
  for (const [key, en, zh] of [
    ["title", "Firmware update", "固件升级"],
    ["kernel", "Kernel", "内核版本"],
    ["bootSource", "Boot source", "当前启动来源"],
    ["ram", "RAM test image", "内存测试镜像"],
    ["nand", "NAND system", "NAND 系统"],
    ["unknown", "Unknown", "未知"],
    ["settings", "Settings storage", "设置存储"],
    ["data", "NAND data partition", "NAND data 分区"],
    ["temporary", "Temporary storage", "临时存储"],
    ["file", "Local upgrade package", "本地升级包"],
    ["check", "Upload and verify", "上传并校验"],
    ["uploading", "Uploading…", "正在上传…"],
    ["checking", "Verifying package…", "正在校验升级包…"],
    ["trust", "Only compatibility and integrity were checked. Install only firmware you trust.", "仅校验了机型兼容性和完整性，请确认你信任固件来源。"],
    ["miniVerified", "{0} · Linux {1} · model and image checks passed.", "{0} · Linux {1} · 型号和镜像校验通过。"],
    ["miniCanInstall", "Upload a MINI S1I package. Large packages use the Micro-USB recovery page.", "上传 MINI S1I 升级包。大包通过 Micro‑USB 恢复页面安装。"],
    ["miniUSBVerified", "{0} · Linux {1} · verified. Installation continues in the USB recovery page.", "{0} · Linux {1} · 校验通过。确认后到 USB 恢复页面安装。"],
    ["miniUSBConfirm", "Restart to install {0}? Connect your computer with Micro-USB. After restart, open http://192.168.78.1/ and upload this same file.", "重启并安装 {0}？请用 Micro‑USB 连接电脑，重启后打开 http://192.168.78.1/ 并上传同一个固件文件。"],
    ["miniUSBRebooting", "Restarting into USB recovery. Open http://192.168.78.1/ after the USB network reconnects.", "正在进入 USB 恢复环境。USB 网络接通后打开 http://192.168.78.1/。"],
    ["miniVerifyOnly", "Package verification is available. Installation requires MINI S1I recovery.", "可以校验升级包，安装需要 MINI S1I 恢复环境。"],
    ["migrate", "Back up and update Recovery", "备份并更新 Recovery"],
    ["migration", "Finish migration with the bundled Recovery. No file selection is needed.", "请用过渡包内置的 Recovery 完成迁移，无需再选文件。"],
    ["migrationLogin", "Sign in with a Web password or use the USB management link to finish migration.", "请用管理密码登录或通过 USB 管理网口完成迁移。"],
    ["migrationConfirm", "Back up the current Recovery, install the bundled version and restart? Keep power connected.", "确认备份旧 Recovery、写入内置新版并在校验后重启？请保持供电。"],
    ["migrating", "Checking, backing up and updating Recovery. Keep power connected.", "正在检查、备份并更新 Recovery，请勿断电。"],
    ["migrationRestart", "Verified. Reopen System after restart to confirm read-only protection.", "回读校验通过。设备正在重启，请重新打开系统页确认只读保护。"],
    ["migrationCheck", "Refresh the status before retrying.", "请先刷新状态再决定是否重试。"],
    ["migrationBlocked", "Migration checks failed. Check the diagnostic report.", "迁移检查未通过，请查看诊断报告。"],
    ["migrated", "Recovery verified and read-only. Regular updates are available.", "Recovery 校验通过，已恢复只读保护。现在可以安装普通固件。"],
    ["recoveryRequired", "Matching Recovery unavailable. Check the USB Recovery migration step before updating.", "未检测到配套的 Recovery。请先按本机型过渡指南完成 USB Recovery 更新，再升级固件。"],
    ["install", "Install the CMCC-S1 update image over Micro-USB with Amlogic USB Burning Tool.", "目前通过 Micro‑USB 和 Amlogic USB Burning Tool 安装 CMCC-S1 升级镜像。"],
    ["canInstall", "Upload a CMCC-S1 package and confirm to install in recovery.", "上传 CMCC-S1 升级包，确认后进入恢复环境安装。"],
    ["installed", "Last installed release", "最近安装版本"],
    ["confirm", "Install and reboot", "确认安装并重启"],
    ["confirmText", "Install CMCC-S1 firmware {0}? The device will reboot.", "安装 CMCC-S1 固件 {0}？设备将重启。"],
    ["staged", "{0} · Linux {1} · model and images verified, package saved.", "{0} · Linux {1} · 型号与镜像校验通过，升级包已保存。"],
    ["rebooting", "Rebooting into recovery. Reopen this page after the installation.", "正在重启进入恢复环境。安装完成后可重新打开本页。"],
    ["uploadFailed", "Firmware upload failed.", "固件上传失败。"],
    ["unavailable", "Firmware status could not be read.", "读取固件状态失败。"],
  ]) {
    STRINGS.en["cmcc.speaker.firmware." + key] = en;
    STRINGS.zh["cmcc.speaker.firmware." + key] = zh;
  }
  if (sl1Speaker) {
    const messages = {
      install: ["Requires SL1 A/B U-Boot and a writable inactive slot.", "需要 SL1 双槽引导和可写的备用槽。"],
      canInstall: ["Verify an SL1 package, then confirm to replace the inactive slot.", "选择 SL1 升级包，校验后确认覆盖备用槽。"],
      staged: ["{0} · Linux {1} · Package verified.", "{0} · Linux {1} · 升级包已校验。"],
      confirmText: ["Replace the inactive slot with SL1 {0} and restart? On the first B-to-A upgrade this replaces the factory A system.", "将备用槽覆盖为 SL1 {0} 并重启？首次从 B 升 A 会覆盖 A 槽的原厂系统。"],
      rebooting: ["Restarting to try the updated slot.", "正在重启并试用新槽。"],
    };
    for (const [key, [en, zh]] of Object.entries(messages)) {
      STRINGS.en["cmcc.speaker.firmware." + key] = en;
      STRINGS.zh["cmcc.speaker.firmware." + key] = zh;
    }
  } else if (miniS1Speaker) {
    STRINGS.en["cmcc.speaker.firmware.confirmText"] = "Install MINI S1I firmware {0} and restart?";
    STRINGS.zh["cmcc.speaker.firmware.confirmText"] = "安装 MINI S1I 固件 {0} 并重启？";
  }
}
if (sharedRing) {
  for (const [key, en, zh, de] of [
    ["title", "Wi-Fi setup mode", "配网模式", "WLAN-Einrichtung"],
    ["off", "Off", "已关闭", "Aus"],
    ["switching", "Switching to the speaker hotspot…", "正在切换到音箱热点…", "Wechsel zum Lautsprecher-Hotspot…"],
    ["opening", "Starting…", "正在开启…", "Wird gestartet…"],
    ["closing", "Stopping…", "正在关闭…", "Wird beendet…"],
  ]) {
    STRINGS.en["setup." + key] = en;
    STRINGS.zh["setup." + key] = zh;
    STRINGS.de["setup." + key] = de;
  }
  const card = el("div", "card");
  card.innerHTML = `<div class="ch flat">
    <svg class="i ico" aria-hidden="true"><use href="#i-wifi"/></svg>
    <div class="stack"><h3 id="setup-mode-title" data-i18n="setup.title"></h3>
      <span class="meta" id="setup-mode-state" role="status"></span></div>
    <button class="sw" id="setup-mode" type="button" role="switch" aria-labelledby="setup-mode-title" aria-describedby="setup-mode-state" aria-checked="false" disabled></button>
  </div>`;
  $("setup-again").closest(".card").after(card);
  const toggle = $("setup-mode");
  let busy = false;
  function showSetup(s) {
    if (busy) return;
    const modes = [s.setupAP, s.setupBLE && "Improv BLE"].filter(Boolean);
    toggle.setAttribute("aria-checked", String(modes.length > 0));
    toggle.disabled = !isAdmin() || s.setupBLE === undefined;
    const status = modes.join(" · ") || t("setup.off");
    setText("setup-mode-state", status);
  }
  const renderWithSetup = renderSystem;
  renderSystem = function(s) {
    renderWithSetup(s);
    showSetup(s);
  };
  toggle.onclick = async () => {
    const enable = toggle.getAttribute("aria-checked") !== "true";
    busy = toggle.disabled = true;
    setText("setup-mode-state", t(enable ? "setup.opening" : "setup.closing"));
    try {
      const result = await boardRequest("wifi-provision", { value: Number(enable) }, 55000);
      if (result.starting) {
        setText("setup-mode-state", t("setup.switching"));
        await new Promise(resolve => setTimeout(resolve, 3500));
      }
    } catch (error) {
      toast(describe(error));
    } finally {
      expires = 0;
      busy = false;
      await snapshot().then(showSetup).catch(error => toast(describe(error)));
    }
  };
}
if (sharedVoice) {
  const smartHome = $("view-home");
  const previousHomeCards = smartHome.querySelector(".cols");
  previousHomeCards.hidden = true;
  const integrations = el("div", "cols");
  integrations.innerHTML = `
    <div class="col">
      <div class="card">
        <div class="ch"><h3 class="ct">Home Assistant · ESPHome</h3><span class="hsw"><span class="pill" id="cmcc-esphome-state">–</span><button class="sw" id="cmcc-esphome-switch" type="button" role="switch" aria-label="ESPHome" aria-checked="false" disabled></button></span></div>
        <p class="muted" data-i18n="cmcc.speaker.esphomeSetup"></p>
        <dl class="kv">
          <dt data-i18n="cmcc.speaker.integrationAddress"></dt><dd><code id="cmcc-esphome-address">–</code></dd>
          <dt data-i18n="cmcc.speaker.integrationPort"></dt><dd><code>6053</code></dd>
        </dl>
        <div class="bar"><a class="btn" href="#voice" data-i18n="cmcc.speaker.voiceSettings"></a></div>
      </div>
    </div>
    <div class="col">
      <div class="card">
        <div class="ch"><h3 class="ct">Music Assistant · Sendspin</h3><span class="hsw"><span class="pill" id="cmcc-sendspin-state">–</span><button class="sw" id="cmcc-sendspin-switch" type="button" role="switch" aria-label="Sendspin" aria-checked="false" disabled></button></span></div>
        <p class="muted" data-i18n="cmcc.speaker.sendspinSetup"></p>
        <dl class="kv">
          <dt data-i18n="cmcc.speaker.integrationAddress"></dt><dd><code id="cmcc-sendspin-address">–</code></dd>
          <dt data-i18n="cmcc.speaker.integrationPort"></dt><dd><code>8928</code></dd>
        </dl>
      </div>
    </div>
    <div class="bar wide" id="cmcc-integration-needs-wifi" hidden>
      <a class="btn" href="#wifi" data-i18n="cmcc.speaker.integrationWifi"></a>
    </div>
  `;
  previousHomeCards.after(integrations);
  for (const [key, en, zh] of [
    ["sh.lead", "Connect this speaker to Home Assistant and Music Assistant on your local network.", "将音箱接入同一局域网内的 Home Assistant 和 Music Assistant。"],
    ["cmcc.speaker.esphomeSetup", "Add CMCC-S1 in Home Assistant under Settings → Devices & services → ESPHome, then assign an Assist pipeline. If discovery is unavailable, enter the address and port below.", "在 Home Assistant 的「设置 → 设备与服务 → ESPHome」添加 CMCC-S1，然后分配 Assist 语音流水线。如果没有自动发现，可手动填写下面的地址和端口。"],
    ["cmcc.speaker.sendspinSetup", "Enable the Sendspin player provider in Music Assistant and select the discovered CMCC-S1 player.", "在 Music Assistant 中启用 Sendspin 播放器提供方，然后选择发现的 CMCC-S1 播放器。"],
    ["cmcc.speaker.integrationAddress", "Wi-Fi address", "Wi-Fi 地址"],
    ["cmcc.speaker.integrationPort", "TCP port", "TCP 端口"],
    ["cmcc.speaker.voiceSettings", "Voice settings", "语音设置"],
    ["cmcc.speaker.integrationWifi", "Connect to Wi-Fi", "连接 Wi-Fi"],
    ["cmcc.speaker.integrationListening", "Listening on device", "设备端监听中"],
    ["cmcc.speaker.integrationOffline", "Service offline", "服务未运行"],
    ["cmcc.speaker.integrationDisabled", "Off", "已关闭"],
  ]) {
    STRINGS.en[key] = en.replaceAll("CMCC-S1", document.title);
    STRINGS.zh[key] = zh.replaceAll("CMCC-S1", document.title);
    STRINGS.de[key] = STRINGS.en[key];
  }
  const integrationNames = ["esphome", "sendspin"];
  let integrationWrites = 0;
  async function refreshIntegrations() {
    if (integrationWrites) return;
    try {
      const status = await boardRequest("integrations");
      if (integrationWrites) return;
      for (const service of integrationNames) {
        const enabled = status[service + "Enabled"];
        const button = $("cmcc-" + service + "-switch");
        button.setAttribute("aria-checked", String(enabled));
        button.disabled = !isAdmin();
        setText("cmcc-" + service + "-address", status.address || DASH);
        const label = status[service] ? "cmcc.speaker.integrationListening" : enabled ? "cmcc.speaker.integrationOffline" : "cmcc.speaker.integrationDisabled";
        setPill("cmcc-" + service + "-state", t(label), status[service] ? "on" : enabled ? "warn" : "");
      }
      $("cmcc-integration-needs-wifi").hidden = !!status.address;
    } catch {
      // Connectivity is reported by the shared status banner.
    }
  }
  for (const service of integrationNames) {
    const button = $("cmcc-" + service + "-switch");
    button.onclick = async () => {
      const value = button.getAttribute("aria-checked") === "true" ? 0 : 1;
      integrationWrites++;
      button.disabled = true;
      try {
        await boardRequest("set-integration", {id:service, value});
        button.setAttribute("aria-checked", String(!!value));
        setPill("cmcc-" + service + "-state", t(value ? "cmcc.speaker.integrationListening" : "cmcc.speaker.integrationDisabled"), value ? "on" : "");
      } catch (err) {
        toast(describe(err));
      } finally {
        integrationWrites--;
        button.disabled = !isAdmin();
      }
    };
  }
  every(1600, () => view === "home" && !document.hidden && isAdmin(), refreshIntegrations);

}
if (sharedVoice || miniS1Speaker) {
  const soundCard = el("div", "card");
  const soundHeading = el("h3", "ct"), soundRows = el("ul", "rows");
  soundHeading.dataset.i18n = "cmcc.speaker.sounds";
  soundCard.append(soundHeading, soundRows);
  $("view-sound").querySelector(".col .card.first").after(soundCard);
  STRINGS.en["cmcc.speaker.sounds"] = "Chimes";
  STRINGS.zh["cmcc.speaker.sounds"] = "提示音";
  STRINGS.de["cmcc.speaker.sounds"] = "Signaltöne";
  const soundSwitches = [
    ["operation", "operation_sounds", "Operation sounds", "操作提示音", "Bedientöne"],
    ["startup", "startup_chime", "Startup chime", "开机提示音", "Startton"],
    ["wake", "wake_chime", "Wake chime", "唤醒提示音", "Aktivierungston"],
  ].map(([setting, id, en, zh, de]) => {
    const key = "cmcc.speaker.sounds." + setting;
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
    STRINGS.de[key] = de;
    const row = el("li"), label = el("span"), toggle = el("button", "sw");
    label.id = "cmcc-sound-" + setting;
    label.dataset.i18n = key;
    toggle.type = "button";
    toggle.disabled = true;
    toggle.setAttribute("role", "switch");
    toggle.setAttribute("aria-labelledby", label.id);
    toggle.setAttribute("aria-checked", "false");
    row.append(label, toggle);
    soundRows.append(row);
    return {setting, id, toggle};
  });
  let chimeSelect, chimePreview, previewingChime = false;
  if (s1Speaker) {
    STRINGS.en["cmcc.speaker.sounds.chimeSelect"] = "Startup & calibration chime";
    STRINGS.zh["cmcc.speaker.sounds.chimeSelect"] = "开机与声学校准音乐";
    STRINGS.en["cmcc.speaker.sounds.preview"] = "Preview";
    STRINGS.zh["cmcc.speaker.sounds.preview"] = "试听";
    const chimeRow = el("li");
    const chimeLabel = el("span");
    chimeLabel.dataset.i18n = "cmcc.speaker.sounds.chimeSelect";
    const chimeWrap = el("div", "bar");
    chimeWrap.style.margin = "0";
    chimeSelect = document.createElement("select");
    chimeSelect.id = "cmcc-startup-chime-select";
    chimeSelect.disabled = true;
    chimePreview = el("button", "ghost");
    chimePreview.type = "button";
    chimePreview.dataset.i18n = "cmcc.speaker.sounds.preview";
    chimePreview.disabled = true;
    chimeWrap.append(chimeSelect, chimePreview);
    chimeRow.append(chimeLabel, chimeWrap);
    soundRows.append(chimeRow);
  }
  let sounds, soundRevision = 0, savingSound = false;
  function renderSounds() {
    for (const {setting, toggle} of soundSwitches) {
      toggle.setAttribute("aria-checked", String(!!sounds?.[setting]));
      toggle.disabled = savingSound || !sounds || !isAdmin();
    }
    if (chimeSelect && sounds?.chimes?.length) {
      const sig = JSON.stringify(sounds.chimes);
      if (chimeSelect.dataset.sig !== sig) {
        chimeSelect.dataset.sig = sig;
        chimeSelect.replaceChildren(...sounds.chimes.map(c => {
          const opt = document.createElement("option");
          opt.value = String(c.id);
          opt.textContent = `${c.id}. ${c.name}`;
          return opt;
        }));
      }
      if (document.activeElement !== chimeSelect) {
        chimeSelect.value = String(sounds.startupChime || 1);
      }
      chimeSelect.disabled = savingSound || !sounds || !isAdmin();
      chimePreview.disabled = previewingChime || !sounds || !isAdmin();
    }
  }
  if (chimeSelect) {
    chimeSelect.onchange = async () => {
      const id = Number.parseInt(chimeSelect.value, 10) || 1;
      soundRevision++;
      savingSound = true;
      renderSounds();
      try {
        sounds = await boardRequest("sound-settings", {id: "startup_chime_id", value: id});
        toast(t("com.saved"), true);
      } catch (err) {
        toast(describe(err));
      } finally {
        savingSound = false;
        renderSounds();
      }
    };
    chimePreview.onclick = async () => {
      if (previewingChime) return;
      const id = Number.parseInt(chimeSelect.value, 10) || 1;
      previewingChime = true;
      renderSounds();
      try {
        await boardRequest("preview-chime", {value: id}, 12000);
      } catch (err) {
        toast(describe(err));
      } finally {
        previewingChime = false;
        renderSounds();
      }
    };
  }
  for (const {setting, id, toggle} of soundSwitches) {
    toggle.onclick = async () => {
      soundRevision++;
      savingSound = true;
      renderSounds();
      try {
        sounds = await boardRequest("sound-settings", {id, value: sounds[setting] ? 0 : 1});
      } catch (err) {
        toast(describe(err));
      } finally {
        savingSound = false;
        renderSounds();
      }
    };
  }
  every(1500, () => view === "sound" && !document.hidden, async () => {
    if (!isAdmin() || savingSound) {
      renderSounds();
      return;
    }
    const revision = soundRevision;
    try {
      const settings = await boardRequest("sound-settings");
      if (revision === soundRevision) sounds = settings;
    } catch {
      if (revision === soundRevision) sounds = null;
    }
    renderSounds();
  });

}
if (sharedRing) {
  const ringSettings = document.querySelector('#view-ring [data-switch="ring"]').closest(".card");
  ringSettings.querySelector("[data-rows]").dataset.rows =
    miniS1Speaker ? "ring.brightness ring.red ring.green ring.blue ring.standby volume.ring svc:bootanim" : "ring.brightness ring.standby volume.ring svc:bootanim";
  SETTINGS["ring.brightness"] = {unit:"%"};
  Object.assign(STRINGS.zh, {
    "feature.ring": "灯环",
    "lr.ring": "灯环",
    "ring.brightness": "亮度",
    "ring.brightness:help": "统一调节灯环各类灯效的亮度。",
    "ring.standby": "待机灯",
    "ring.standby:help": "暂停或停止播放时显示待机灯色。",
    "feature.bootanim": "启动动画",
    "feature.bootanim:help": "启动时青色灯段沿灯环转动。",
    "feature.visualizer": "音乐灯效",
    "lr.vizNote": "灯环随扬声器的实际播放信号变化。",
    "visualizer.style": "样式",
    "visualizer.style=level": "电平",
    "visualizer.style=spectrum": "频谱",
    "visualizer.style:help": "电平模式随音量改变亮灯颗数。频谱模式显示七个频段。",
    "volume.ring": "显示音量调节",
    "volume.ring:help": "调节音量时短暂显示橘色档位。",
  });
  STRINGS.en["ring.brightness"] = "Brightness";
  STRINGS.de["ring.brightness"] = "Helligkeit";
  STRINGS.en["ring.standby"] = "Standby light";
  STRINGS.en["ring.standby:help"] = "Show the standby color when playback is paused or stopped.";
  STRINGS.de["ring.standby"] = "Standby-Licht";
  STRINGS.de["ring.standby:help"] = "Zeigt die Standby-Farbe bei pausierter oder gestoppter Wiedergabe.";
  STRINGS.zh["lr.lead"] = "查看灯环各段的实时颜色，设置待机灯色。";
  STRINGS.en["lr.red"] = "Orange segments show the volume step. Cyan segments point toward the voice during wake-up.";
  STRINGS.zh["lr.red"] = "橘色灯段显示音量档位。唤醒时，青色灯段指示识别到的方向。";
  STRINGS.de["lr.red"] = "Orange Segmente zeigen die Lautstärkestufe. Türkise Segmente zeigen beim Aufwecken die erkannte Richtung.";
}
if (s1Speaker) {
  // A pending live refresh must not replace a newly selected boot log.
  let logRequest = 0;
  refreshLog = async function () {
    const request = ++logRequest;
    const source = $("log-src").value;
    try {
      const data = await api("log=" + source, null, 15000);
      if (request !== logRequest) return;
      logText = data.text ?? t("dbg.noPrevious");
      renderLog();
    } catch (err) {
      if (request === logRequest) $("log").textContent = describe(err);
    }
  };
  Object.assign(STRINGS.zh, {
    "dbg.previous": "上次启动（pstore）",
    "dbg.noPrevious": "暂无上次启动日志。断电后内存中的日志会丢失。",
    "cmcc.speaker.limit": "当前调频上限",
  });
  STRINGS.en["cmcc.speaker.limit"] = "Frequency limit";
  STRINGS.de["cmcc.speaker.limit"] = "Taktgrenze";
  $("cpu-max").previousElementSibling.dataset.i18n = "cmcc.speaker.limit";
  let anchor = $("cpu-gov");
  for (const [id, zh, en, de] of [
    ["s1-clock-max", "固件最高频率", "Firmware maximum", "Firmware-Höchsttakt"],
    ["s1-clock-rate", "最短调频间隔", "Minimum update interval", "Mindestintervall"],
    ["s1-clock-count", "累计切频次数", "Frequency changes", "Taktwechsel"],
    ["s1-reset", "本次启动复位码", "Boot reset code", "Reset-Code"],
  ]) {
    STRINGS.zh[id] = zh;
    STRINGS.en[id] = en;
    STRINGS.de[id] = de;
    const term = el("dt"), value = el("dd");
    term.dataset.i18n = id;
    value.id = id;
    anchor.after(term, value);
    anchor = value;
  }
}
if (miniS1Speaker) {
  const ratedTitle = el("dt"), ratedValue = el("dd");
  ratedTitle.dataset.i18n = "mini.ratedCpu";
  ratedValue.textContent = "1500 MHz";
  $("cpu-max").after(ratedTitle, ratedValue);
  $("cpu-max").previousElementSibling.dataset.i18n = "mini.cpuLimit";
  $("cpu-freq").previousElementSibling.dataset.i18n = "mini.currentFreq";
  const tempNote = el("p", "muted");
  tempNote.id = "mini-temp-unavailable";
  tempNote.dataset.i18n = "mini.tempUnavailable";
  $("temps").after(tempNote);
  Object.assign(STRINGS.zh, {"mini.currentFreq":"当前频率（MHz）", "mini.ratedCpu":"芯片标称最高频率", "mini.cpuLimit":"内核调频上限", "mini.tempUnavailable":"当前没有板载温度读数"});
  Object.assign(STRINGS.en, {"mini.currentFreq":"Current frequency (MHz)", "mini.ratedCpu":"Chip rated maximum", "mini.cpuLimit":"Kernel frequency limit", "mini.tempUnavailable":"No board temperature reading available"});
  Object.assign(STRINGS.de, {"mini.currentFreq":"Aktueller Takt (MHz)", "mini.ratedCpu":"Nennfrequenz (max.)", "mini.cpuLimit":"Taktgrenze des Kernels", "mini.tempUnavailable":"Kein Temperaturmesswert verfügbar"});
  for (const [key, en, zh, de] of [
    ["ring.red", "Red balance", "红光校准", "Rotabgleich"],
    ["ring.green", "Green balance", "绿光校准", "Grünabgleich"],
    ["ring.blue", "Blue balance", "蓝光校准", "Blauabgleich"],
  ]) {
    speakerRingDefaults[key] = "100";
    SETTINGS[key] = {unit:"%"};
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
    STRINGS.de[key] = de;
  }
  $("lr-mic").closest(".hero").querySelector(".hero-main").append(colours);
  document.querySelector('#view-ring [data-switch="visualizer"]')?.closest(".card")?.remove();
  Object.assign(STRINGS.zh, {
    "lr.lead": "查看整圈颜色并设置待机灯色。",
    "lr.red": "灯环的红、绿、蓝通道控制整圈。",
    "feature.bootanim": "开机闪烁",
    "feature.bootanim:help": "开机时灯环闪烁三次。",
    "cmcc.led": "待机灯色",
  });
  Object.assign(STRINGS.en, {
    "lr.lead": "View the ring and set its standby colour.",
    "lr.red": "The red, green and blue channels set the colour of the whole ring.",
    "feature.bootanim": "Startup blink",
    "feature.bootanim:help": "The ring blinks three times at startup.",
    "cmcc.led": "Standby colour",
  });
}
if (sl1Speaker) {
  const hero = $("lr-mic").closest(".hero");
  hero.querySelector(".hero-main").append(colours);

  Object.assign(STRINGS.zh, {
    "lr.lead":"查看底部状态灯，设置待机灯色。",
    "lr.red":"调节主音量时亮橘色，档位越高越亮。麦克风静音时亮红色。",
    "feature.ring":"状态灯", "lr.ring":"状态灯", "feature.ring:help":"控制底部 RGB 状态灯。",
    "ring.brightness:help":"统一调节底部状态灯的亮度。",
    "feature.bootanim":"开机闪烁", "feature.bootanim:help":"开机时底部蓝灯闪烁三次。",
    "lr.vizNote":"播放时，底部状态灯随扬声器的声音变化。",
    "visualizer.style:help":"电平模式随声音强弱改变亮度。频谱模式用颜色显示能量最强的频段。",
    "cmcc.led":"待机灯色（RGB 驱动值）",
  });
  Object.assign(STRINGS.en, {
    "nav.ring":"Status light", "lr.lead":"View the lower status light and set its idle colour.",
    "lr.red":"Volume changes light the LED orange. Higher levels are brighter. Red means the microphones are muted.",
    "lr.ring":"Status light", "feature.ring":"Status light", "feature.ring:help":"Control the lower RGB indicator.",
    "feature.bootanim":"Startup blink", "feature.bootanim:help":"The blue indicator blinks three times at startup.",
    "lr.vizNote":"The indicator follows the sound playing through the speaker.",
    "visualizer.style:help":"Level follows the playback loudness. Spectrum colours the LED by the strongest frequency band.",
    "volume.ring:help":"Show the master volume in orange for two seconds.",
    "cmcc.led":"Idle colour (RGB drive levels)",
  });
  Object.assign(STRINGS.de, {
    "nav.ring":"Statuslicht", "lr.lead":"Das untere Statuslicht anzeigen und seine Ruhefarbe einstellen.",
    "lr.ring":"Statuslicht", "feature.ring":"Statuslicht", "feature.bootanim":"Startblinken",
    "feature.bootanim:help":"Die blaue LED blinkt beim Start dreimal.",
    "lr.vizNote":"Die LED reagiert auf die Audiowiedergabe.",
    "visualizer.style:help":"Pegel steuert die Helligkeit. Spektrum zeigt das stärkste Frequenzband als Farbe.",
    "volume.ring:help":"Die LED zeigt die Lautstärke zwei Sekunden lang orange an.",
    "lr.red":"Lautstärkeänderungen lassen die LED orange leuchten. Höhere Stufen leuchten heller. Rot zeigt stummgeschaltete Mikrofone an.",
    "cmcc.led":"Ruhefarbe (RGB-Steuerwerte)",
  });
}
if (sharedRing) {
  every(120, () => (view === "ring" || sl1Speaker && view === "overview") && !document.hidden && isAdmin(), async () => {
    try {
      const frame = await boardRequest("ring-frame", undefined, 2000);
      if (sl1Speaker || miniS1Speaker) {
        liveRingFrame = frame;
        liveRingFrameAt = performance.now();
      }
      renderRing(frame);
    } catch {
      // The regular status poll reports connectivity.
    }
  });
  const ringLightSensor = $("lr-light");
  ringLightSensor.hidden = ringLightSensor.previousElementSibling.hidden = true;
  STRINGS.zh["lr.now"] = "当前状态";
}
if (sharedVoice || miniS1Speaker) {
  for (const [key, en, zh] of [
    ["mini.localWake", "Local wake word", "本地唤醒"],
    ["cmcc.speaker.echo", "Echo cancellation", "回声消除"],
    ["cmcc.speaker.calibration", "Acoustic calibration", "声学校准"],
    ["cmcc.speaker.waiting", "Waiting for wake word", "等待唤醒"],
    ["cmcc.speaker.muted", "Microphone muted", "麦克风已静音"],
    ["cmcc.speaker.offline", "Assistant offline", "语音服务离线"],
    ["cmcc.speaker.error", "Assist error", "Assist 出错"],
    ["cmcc.speaker.noReference", "Playback reference unavailable", "缺少扬声器回采参考"],
    ["cmcc.speaker.echoStandby", "Waiting for playback reference", "等待播放回采"],
    ["cmcc.speaker.echoError", "Audio processing error", "音频处理异常"],
    ["cmcc.speaker.noDirection", "Awaiting a clear sound source", "等待明确声源"],
    ["cmcc.speaker.orientation", "Align microphone positions", "校准麦克风方位"],
    ["cmcc.speaker.orientHelp", "Hold your mouth close to the selected hole, click Measure, and speak for two seconds.", "先将嘴靠近所选拾音孔，点「测量」后说一个短句，保持两秒。"],
    ["cmcc.speaker.mapped", "Saved", "已保存"],
    ["cmcc.speaker.tryCloser", "Try again with your mouth 2–3 cm from the selected hole.", "请把嘴移到离所选拾音孔约 2–3 厘米，再测一次。"],
    ["cmcc.speaker.usedMic", "This channel is saved for another hole. Check the selected position.", "这一路已保存到另一个拾音孔，请核对所选方位。"],
    ["cmcc.speaker.measure", "Measure", "测量"],
    ["cmcc.speaker.front", "Top · mute", "上方 · 静音键"],
    ["cmcc.speaker.right", "Right · volume up", "右侧 · 音量＋"],
    ["cmcc.speaker.bottom", "Bottom · play/pause", "下方 · 播放／暂停键"],
    ["cmcc.speaker.left", "Left · volume down", "左侧 · 音量－"],
    ["cmcc.speaker.calibrate", "Measure room acoustics", "测量房间声学"],
    ["cmcc.speaker.measuring", "Measuring…", "测量中…"],
    ["cmcc.speaker.uncalibrated", "Pending calibration", "待校准"],
    ["cmcc.speaker.enabled", "On", "已启用"],
    ["cmcc.speaker.hint", "Top view. Microphone mute at the top, volume down left, volume up right, play/pause below, phone in the center.", "俯视图。上方静音、左减右加、下方播放／暂停，中央为电话键。"],
    ["cmcc.speaker.nearPlay", "Play/Pause", "播放／暂停"],
    ["cmcc.speaker.micChannel", "Microphone {0}", "麦克风通道 {0}"],
    ["cmcc.speaker.measureTimeout", "Connection interrupted during measurement. Reconnect and check the saved position.", "测量期间连接中断。请在重连后确认该方位是否已保存。"],
    ["s1.wakeCustomTitle", "Custom wake words (Sherpa-ONNX)", "自定义唤醒词（Sherpa-ONNX 热加载）"],
    ["s1.wakeCustomHint", "One wake phrase per line (Chinese, English, or raw sherpa-onnx @ tokens). Saves to persistent storage and hot-reloads immediately without restarting voice services.", "每行一个唤醒词（支持中文、英文或原生 sherpa-onnx @ 音素规则）。保存后立即热加载，无需重启语音服务。"],
    ["s1.wakeScore", "Boost score (0.5–4)", "触发加权分（0.5–4）"],
    ["s1.wakeThreshold", "Threshold (0–1)", "触发阈值（0–1）"],
    ["s1.wakeThreads", "Inference threads", "推理线程"],
    ["s1.wakeThreads1", "1 (low power, recommended)", "1 线程（低功耗，推荐）"],
    ["s1.wakeThreads2", "2 (lower latency, high CPU)", "2 线程（低延迟，高占用）"],
    ["s1.wakeThreads3", "3 threads", "3 线程"],
    ["s1.wakeThreads4", "4 threads", "4 线程"],
    ["s1.wakeSave", "Save & hot-reload", "保存并热加载"],
    ["s1.wakeSaving", "Reloading…", "热加载中…"],
    ["s1.wakeSaved", "Wake words reloaded", "唤醒词已热加载"],
    ["s1.wakeStatus", "Engine status", "引擎状态"],
    ["s1.wakeLastMatch", "Last matched", "最近命中"],
    ["s1.wakeCompiled", "Compiled tokens", "已编译音素"],
    ["s1.wakeReady", "Active ({0} keywords, reloads: {1})", "运行中（{0} 个词条，热加载 {1} 次）"],
    ["s1.wakeOffline", "Daemon offline", "守护进程未运行"],
    ["s1.proxNear", "Near", "近"],
    ["s1.proxMid", "Mid", "中"],
    ["s1.proxFar", "Far", "远"],
    ["s1.wakeLiveDoa", "Live DOA", "实时声源定位"],
    ["s1.wakeLastDoa", "Last wake DOA", "最近唤醒定位"],
    ["s1.wakeDoaUnlocked", "Direction not locked", "未锁定方向"],
    ["s1.doaLeds", "{0} LEDs", "{0} 颗灯"],
    ["s1.doaCoh", "coh {0}", "相干 {0}"],
  ]) {
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
  }
  if (sl1Speaker) {
    for (const [angle, key, en, zh, de] of [
      [0, "front", "Front", "正前方", "Vorne"], [90, "right", "Right", "右侧", "Rechts"],
      [180, "back", "Back", "后方", "Hinten"], [270, "left", "Left", "左侧", "Links"],
    ]) {
      const label = "cmcc.near." + key;
      STRINGS.en[label] = en;
      STRINGS.zh[label] = zh;
      STRINGS.de[label] = de;
      BEAM_BUTTONS[angle / 90] = [angle, label];
    }
    Object.assign(STRINGS.zh, {"cmcc.speaker.front":"上方静音键 · 0°", "cmcc.speaker.right":"右侧音量＋ · 90°", "cmcc.speaker.orientHelp":"从静音键一侧约半米处说两秒，再从音量＋一侧重复。", "cmcc.speaker.hint":"俯视图以静音键为 0°，音量＋为 90°。下方短条是状态灯。"});
    Object.assign(STRINGS.en, {"cmcc.speaker.front":"Mute · 0°", "cmcc.speaker.right":"Volume up · 90°", "cmcc.speaker.orientHelp":"Measure two seconds of speech from half a metre away, first by the mute key, then by volume up.", "cmcc.speaker.hint":"Top view. Mute is 0°, volume up is 90°. The lower bar is the status light."});
  }
  if (sl1Speaker) {
    for (const [key, en, zh] of [
      ["bottom", "Play · 180°", "下方播放键 · 180°"], ["left", "Volume down · 270°", "左侧音量－ · 270°"],
      ["upperRight", "Upper right · 30°", "右上拾音孔 · 30°"], ["lowerRight", "Lower right · 150°", "右下拾音孔 · 150°"],
      ["lowerLeft", "Lower left · 210°", "左下拾音孔 · 210°"], ["upperLeft", "Upper left · 330°", "左上拾音孔 · 330°"],
    ]) {
      STRINGS.en["cmcc.speaker." + key] = en;
      STRINGS.zh["cmcc.speaker." + key] = zh;
    }
    STRINGS.zh["cmcc.speaker.orientHelp"] = "站在所选方位，距音箱约半米，点「测量」并说话两秒。可先测静音键和音量＋两侧，再按需补测其他方位。";
    STRINGS.en["cmcc.speaker.orientHelp"] = "Speak for two seconds from the selected direction, half a metre away. Start at mute and volume up, then measure other directions as needed.";
    STRINGS.zh["cmcc.axisUnclear"] = "未取得稳定时差。请从所选方位说话两秒。";
    STRINGS.en["cmcc.axisUnclear"] = "No stable arrival times. Speak from the selected direction for two seconds.";
    STRINGS.zh["cmcc.axisConflict"] = "测得的方位与已保存的结果不一致，请确认位置后重测。";
    STRINGS.en["cmcc.axisConflict"] = "This measurement disagrees with the saved directions. Check the position and measure again.";
  }
  STRINGS.en["vc.hint"] = STRINGS.en["cmcc.speaker.hint"];
  STRINGS.zh["vc.hint"] = STRINGS.zh["cmcc.speaker.hint"];
  if (s1Speaker || miniS1Speaker) BEAM_BUTTONS.splice(0, BEAM_BUTTONS.length,
    [0, "cmcc.speaker.nearPlay"], [90, "vc.near.down"], [180, "vc.near.mic"], [270, "vc.near.up"]);
  $("vc-listen").append(micDetail, microphones);

  const snrValue = $("vc-snr");
  snrValue.hidden = snrValue.previousElementSibling.hidden = true;
  for (const key of ["vc.lgLevel", "vc.lgBeam"])
    $("vc-listen").querySelector('[data-i18n="' + key + '"]').parentElement.hidden = true;
  const micLevels = Array.from({length: sl1Speaker ? 6 : 4}, () => {
    const label = el("dt"), reading = el("dd", "", DASH);
    snrValue.before(label, reading);
    return {label, reading};
  });

  const controls = el("dl", "kv");
  for (const key of ["echo", "calibration"]) {
    const term = el("dt"), value = el("dd", "", DASH);
    term.dataset.i18n = "cmcc.speaker." + key;
    value.id = "cmcc-voice-" + key;
    controls.append(term, value);
  }
  $("voice-calibration").append(controls);
  const calibrate = el("button", "ghost");
  calibrate.type = "button";
  calibrate.dataset.i18n = "cmcc.speaker.calibrate";
  let measuring = false;
  calibrate.onclick = async () => {
    if (measuring) return;
    measuring = calibrate.disabled = measure.disabled = true;
    calibrate.textContent = t("cmcc.speaker.measuring");
    try {
      await boardRequest("voice-calibrate", {}, 16000);
    } catch (error) {
      toast(error.message);
    } finally {
      measuring = false;
      calibrate.textContent = t("cmcc.speaker.calibrate");
      await refreshVoice();
    }
  };
  const orientation = el("details", "more");
  const summary = el("summary");
  summary.dataset.i18n = "cmcc.speaker.orientation";
  const hint = el("p", "note");
  hint.dataset.i18n = "cmcc.speaker.orientHelp";
  const actions = el("div", "bar");
  const positions = el("div", "cmcc-mic-positions");
  positions.setAttribute("role", "group");
  positions.dataset.i18nAria = "cmcc.speaker.orientation";
  const micSides = sl1Speaker ? ["front", "right", "bottom", "left", "upperRight", "lowerRight", "lowerLeft", "upperLeft"] : ["front", "right", "bottom", "left"];
  let selectedPosition;
  const positionButtons = micSides.map((side, index) => {
    const button = el("button", "ghost");
    button.type = "button";
    button.dataset.i18n = "cmcc.speaker." + side;
    button.setAttribute("aria-pressed", "false");
    button.onclick = () => selectPosition(index);
    positions.append(button);
    return button;
  });
  function selectPosition(index) {
    if (index === selectedPosition) return;
    positionButtons[selectedPosition]?.setAttribute("aria-pressed", "false");
    selectedPosition = index;
    positionButtons[index].setAttribute("aria-pressed", "true");
  }
  const measure = el("button", "ghost");
  measure.type = "button";
  measure.dataset.i18n = "cmcc.speaker.measure";
  measure.disabled = true;
  measure.onclick = async () => {
    if (measuring || selectedPosition == null) return;
    const position = selectedPosition;
    measuring = calibrate.disabled = measure.disabled = true;
    measure.textContent = t("cmcc.speaker.measuring");
    try {
      await boardRequest("voice-orient", {value:position});
      if (selectedPosition === position && position < positionButtons.length-1) selectPosition(position + 1);
    } catch (error) {
      const messages = {
        "orientation signal unclear": "cmcc.speaker.tryCloser",
        "no consistent voice direction": "cmcc.axisUnclear",
        "inconsistent microphone directions": "cmcc.axisConflict",
        "microphone already mapped to another position": "cmcc.speaker.usedMic",
      };
      const message = error.name === "TimeoutError" || error instanceof TypeError
        ? "cmcc.speaker.measureTimeout" : messages[error.message];
      toast(message ? t(message) : error.message);
    } finally {
      measuring = false;
      measure.textContent = t("cmcc.speaker.measure");
      await refreshVoice();
    }
  };
  actions.append(measure);

  // S1 enhanced acoustic controls: Room EQ summary, Baseline buttons, 4-mic health,
  // Hands-free covered-mic calibration wizard, Reset orientation, DOA angle offset.
  let roomEqSummaryEl, micHealthBox, setBaseBtn, resetBaseBtn;
  let coveredStartBtn, coveredCancelBtn, coveredStatusEl, orientResetBtn, doaOffsetInput, doaOffsetOut;
  if (s1Speaker) {
    const eqTerm = el("dt", "", "自动低频补偿");
    roomEqSummaryEl = el("dd", "", DASH);
    controls.append(eqTerm, roomEqSummaryEl);

    micHealthBox = el("div", "note");
    micHealthBox.style.cssText = "margin:8px 0;font-size:.86rem;line-height:1.55;";

    setBaseBtn = el("button", "ghost", "设当前位置为参考基准");
    setBaseBtn.type = "button";
    setBaseBtn.onclick = async () => {
      try {
        await boardRequest("voice-room-baseline", {name: "current"});
        toast("已将当前位置设为声学参考基准", true);
        await refreshVoice();
      } catch (err) { toast(err.message); }
    };
    resetBaseBtn = el("button", "ghost", "恢复出厂基准");
    resetBaseBtn.type = "button";
    resetBaseBtn.onclick = async () => {
      try {
        await boardRequest("voice-room-baseline", {name: "default"});
        toast("已恢复出厂声学参考基准", true);
        await refreshVoice();
      } catch (err) { toast(err.message); }
    };

    const coveredBox = el("div", "note");
    coveredBox.style.cssText = "padding:10px 12px;border:1px solid var(--field-line);border-radius:10px;margin:8px 0;";
    const coveredTitle = el("strong", "", "推荐：免靠近「堵孔说话」自动校准");
    const coveredDesc = el("p", "muted", "按提示依次用指腹稳稳堵住 3 个拾音孔（第 4 个自动推导），正常距离说出唤醒词或一句话即可自动识别并切换下一步。");
    coveredDesc.style.margin = "4px 0 8px";
    coveredStatusEl = el("p", "", "");
    coveredStatusEl.style.cssText = "margin:6px 0;font-weight:500;";
    const coveredBar = el("div", "bar");
    coveredStartBtn = el("button", "pri", "开始堵孔自动校准");
    coveredStartBtn.type = "button";
    coveredCancelBtn = el("button", "ghost danger", "取消校准");
    coveredCancelBtn.type = "button";
    coveredCancelBtn.hidden = true;
    orientResetBtn = el("button", "ghost", "恢复默认方位 [0,1,2,3]");
    orientResetBtn.type = "button";
    coveredStartBtn.onclick = async () => {
      try {
        await boardRequest("voice-orient-covered-start", {});
        await refreshVoice();
      } catch (err) { toast(err.message); }
    };
    coveredCancelBtn.onclick = async () => {
      try {
        await boardRequest("voice-orient-covered-cancel", {});
        await refreshVoice();
      } catch (err) { toast(err.message); }
    };
    orientResetBtn.onclick = async () => {
      try {
        await boardRequest("voice-orient-reset", {});
        toast("已恢复 CMCC-S1 出厂麦克风方位 [0, 1, 2, 3]", true);
        await refreshVoice();
      } catch (err) { toast(err.message); }
    };
    coveredBar.append(coveredStartBtn, coveredCancelBtn, orientResetBtn);
    coveredBox.append(coveredTitle, coveredDesc, coveredStatusEl, coveredBar);

    const doaBar = el("div", "bar");
    doaBar.style.marginTop = "10px";
    const doaLbl = el("label", "", "灯环方向角度微调 ");
    doaOffsetInput = document.createElement("input");
    Object.assign(doaOffsetInput, {type: "range", min: -45, max: 45, step: 5, value: 0});
    doaOffsetOut = el("output", "", "0°");
    doaOffsetInput.oninput = () => {
      const v = Number(doaOffsetInput.value);
      doaOffsetOut.textContent = (v > 0 ? "+" : "") + v + "°";
    };
    doaOffsetInput.onchange = async () => {
      try {
        await boardRequest("voice-doa-offset", {value: Number(doaOffsetInput.value)});
        toast("已保存灯环指向微调", true);
      } catch (err) { toast(err.message); }
    };
    doaBar.append(doaLbl, doaOffsetInput, doaOffsetOut);

    orientation.append(summary, coveredBox, doaBar, hint, positions, actions);
  } else {
    orientation.append(summary, hint, positions, actions);
  }
  const roomActions = el("div", "bar");
  roomActions.append(calibrate);
  if (s1Speaker) roomActions.append(setBaseBtn, resetBaseBtn);
  controls.after(roomActions, ...(s1Speaker ? [micHealthBox, orientation] : [orientation]));

  const wakeCard = el("div", "card");
  wakeCard.hidden = true;
  const wakeHeading = el("h3", "ct");
  wakeHeading.dataset.i18n = "s1.wakeCustomTitle";
  const wakeHint = el("p", "note");
  wakeHint.dataset.i18n = "s1.wakeCustomHint";
  const wakeArea = document.createElement("textarea");
  wakeArea.rows = 4;
  wakeArea.style.cssText = "width:100%;font:inherit;color:inherit;background:var(--field);border:1px solid var(--field-line);border-radius:10px;padding:8px 11px;resize:vertical;margin:8px 0;";
  const wakeParams = el("div", "bar");
  const wakeScoreLabel = el("label", "", "");
  const wakeScoreText = el("span", "note");
  wakeScoreText.dataset.i18n = "s1.wakeScore";
  const wakeScoreInput = document.createElement("input");
  wakeScoreInput.type = "number";
  wakeScoreInput.min = "0.5";
  wakeScoreInput.max = "4";
  wakeScoreInput.step = "0.1";
  wakeScoreInput.style.width = "90px";
  wakeScoreLabel.append(wakeScoreText, document.createTextNode(" "), wakeScoreInput);
  const wakeThreshLabel = el("label", "", "");
  const wakeThreshText = el("span", "note");
  wakeThreshText.dataset.i18n = "s1.wakeThreshold";
  const wakeThreshInput = document.createElement("input");
  wakeThreshInput.type = "number";
  wakeThreshInput.min = "0";
  wakeThreshInput.max = "1";
  wakeThreshInput.step = "0.05";
  wakeThreshInput.style.width = "90px";
  wakeThreshLabel.append(wakeThreshText, document.createTextNode(" "), wakeThreshInput);
  const wakeThreadsLabel = el("label", "", "");
  const wakeThreadsText = el("span", "note");
  wakeThreadsText.dataset.i18n = "s1.wakeThreads";
  const wakeThreadsSelect = document.createElement("select");
  for (let n = 1; n <= 4; n++) {
    const opt = document.createElement("option");
    opt.value = String(n);
    const key = "s1.wakeThreads" + n;
    opt.dataset.i18n = key;
    opt.textContent = t(key);
    wakeThreadsSelect.append(opt);
  }
  wakeThreadsLabel.append(wakeThreadsText, document.createTextNode(" "), wakeThreadsSelect);
  const wakeSave = el("button", "pri");
  wakeSave.type = "button";
  wakeSave.dataset.i18n = "s1.wakeSave";
  wakeParams.append(wakeScoreLabel, wakeThreshLabel, wakeThreadsLabel, wakeSave);

  const wakeMeta = el("dl", "kv");
  const wakeStatusTerm = el("dt"), wakeStatusVal = el("dd", "", DASH);
  wakeStatusTerm.dataset.i18n = "s1.wakeStatus";
  const wakeMatchTerm = el("dt"), wakeMatchVal = el("dd", "", DASH);
  wakeMatchTerm.dataset.i18n = "s1.wakeLastMatch";
  const wakeLiveDoaTerm = el("dt"), wakeLiveDoaVal = el("dd", "", DASH);
  wakeLiveDoaTerm.dataset.i18n = "s1.wakeLiveDoa";
  const wakeLastDoaTerm = el("dt"), wakeLastDoaVal = el("dd", "", DASH);
  wakeLastDoaTerm.dataset.i18n = "s1.wakeLastDoa";
  wakeMeta.append(
    wakeStatusTerm, wakeStatusVal,
    wakeMatchTerm, wakeMatchVal,
    wakeLiveDoaTerm, wakeLiveDoaVal,
    wakeLastDoaTerm, wakeLastDoaVal,
  );

  function formatDoaResult(doa, extraParts) {
    if (!doa || doa.angle == null || !Number.isFinite(doa.angle)) return DASH;
    const deg = ((Math.round(doa.angle) % 360) + 360) % 360;
    const parts = [t("vc.dirNear", [deg, t(nearButton(deg))])];
    if (doa.proximity != null && Number.isFinite(doa.proximity)) {
      const proxKey = doa.proximity >= 0.67 ? "s1.proxNear" : doa.proximity >= 0.34 ? "s1.proxMid" : "s1.proxFar";
      parts.push(`${t(proxKey)} (${Math.round(doa.proximity * 100)}%)`);
    }
    if (Array.isArray(extraParts)) {
      for (const part of extraParts) {
        if (part) parts.push(part);
      }
    }
    if (doa.levelDbfs != null && Number.isFinite(doa.levelDbfs)) {
      parts.push(`${fix(doa.levelDbfs, 1)} dBFS`);
    }
    if (doa.coherence != null && Number.isFinite(doa.coherence)) {
      parts.push(t("s1.doaCoh", [fix(doa.coherence, 2)]));
    }
    return parts.join(" · ");
  }

  const wakePreviewWrap = el("details", "more");
  const wakePreviewSummary = el("summary");
  wakePreviewSummary.dataset.i18n = "s1.wakeCompiled";
  const wakePreview = document.createElement("pre");
  wakePreview.style.cssText = "white-space:pre-wrap;word-break:break-all;font-size:.82rem;margin:8px 0 0;";
  wakePreviewWrap.append(wakePreviewSummary, wakePreview);

  wakeCard.append(wakeHeading, wakeHint, wakeArea, wakeParams, wakeMeta, wakePreviewWrap);
  orientation.closest(".card").after(wakeCard);

  // Voiceprint recognition & granular permissions card (CMCC-S1, Sherpa-ONNX CAM++).
  if (s1Speaker) {
    const vpCard = el("div", "card");
    vpCard.id = "s1-voiceprint-card";
    vpCard.innerHTML = `
      <div class="ch">
        <h3 class="ct">声纹识别与对话权限（本地 CAM++）</h3>
        <span class="pill" id="vp-status-pill">未启用</span>
      </div>
      <p class="note">完全本地离线运行（复用 Sherpa-ONNX），支持按成员管理对话权限、控制未注册访客是否允许对话，并将识别到的说话人身份告知大模型。</p>
      <ul class="rows" id="vp-switches">
        <li><span>启用声纹识别门禁</span><button type="button" class="sw" id="vp-sw-enabled" role="switch" aria-checked="false"></button></li>
        <li><span>允许未注册访客对话</span><button type="button" class="sw" id="vp-sw-unknown" role="switch" aria-checked="false"></button></li>
        <li><span>将说话人身份告知大模型</span><button type="button" class="sw" id="vp-sw-inject" role="switch" aria-checked="true"></button></li>
        <li><span>物理电话键允许绕过声纹</span><button type="button" class="sw" id="vp-sw-bypass" role="switch" aria-checked="true"></button></li>
      </ul>
      <div class="bar" style="margin:8px 0">
        <label>灵敏度 <select id="vp-sens">
          <option value="loose">宽松（更易通过）</option>
          <option value="standard">标准（推荐）</option>
          <option value="strict">严格（高安全性）</option>
        </select></label>
        <label>拒绝反馈 <select id="vp-reject">
          <option value="silent">静默忽略</option>
          <option value="flash">灯环红光闪烁</option>
          <option value="prompt">灯环红光 + 轻提示音</option>
        </select></label>
      </div>
      <dl class="kv">
        <dt>声纹模型</dt><dd id="vp-model-info">–</dd>
      </dl>
      <div class="bar" style="margin:6px 0 12px">
        <input type="file" id="vp-model-file" accept=".onnx" style="max-width:240px">
        <button type="button" class="ghost" id="vp-model-upload">上传模型 (.onnx)</button>
        <button type="button" class="ghost" id="vp-test-btn">实时声纹测试</button>
        <button type="button" class="ghost danger" id="vp-test-cancel" hidden>停止测试</button>
      </div>
      <div id="vp-test-box" class="note" hidden style="padding:8px 10px;border:1px solid var(--field-line);border-radius:10px;margin-bottom:10px;"></div>
      <div id="vp-enroll-box" class="note" hidden style="padding:10px 12px;border:1px solid var(--accent, #2b7);border-radius:10px;margin-bottom:10px;"></div>
      <h4 style="margin:10px 0 6px;font-size:.95rem">已注册成员（最多 8 人）</h4>
      <ul class="rows" id="vp-member-list"></ul>
      <div class="bar" style="margin-top:8px">
        <input type="text" id="vp-new-name" placeholder="成员姓名（如：爸爸 / 主人）" maxlength="20" style="width:150px">
        <input type="text" id="vp-new-note" placeholder="身份备注（可选，会传给大模型）" maxlength="80" style="flex:1;min-width:160px">
        <label style="display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="vp-new-allow" checked> 允许对话</label>
        <button type="button" class="pri" id="vp-add-member">添加成员</button>
      </div>
      <details class="more" style="margin-top:10px">
        <summary>最近声纹识别记录</summary>
        <ul class="rows" id="vp-log-list" style="margin-top:6px;font-size:.85rem"></ul>
      </details>
    `;
    wakeCard.after(vpCard);

    let vpBusy = false;
    async function vpAction(body, timeout = 15000) {
      vpBusy = true;
      try {
        const res = await boardRequest("voiceprint", body, timeout);
        renderVoiceprint(res);
        return res;
      } catch (err) {
        toast(err.message);
      } finally {
        vpBusy = false;
      }
    }

    function renderVoiceprint(vp) {
      if (!vp) return;
      const m = vp.model || {};
      const pill = $("vp-status-pill");
      if (!vp.enabled) {
        pill.textContent = "未启用";
        pill.className = "pill";
      } else if (m.loaded) {
        pill.textContent = `运行中 · ${vp.members?.filter(x => x.enrolled).length || 0} 人`;
        pill.className = "pill on";
      } else {
        pill.textContent = m.exists ? "模型待加载" : "缺少模型";
        pill.className = "pill warn";
      }

      $("vp-sw-enabled").setAttribute("aria-checked", String(!!vp.enabled));
      $("vp-sw-unknown").setAttribute("aria-checked", String(!!vp.allowUnknown));
      $("vp-sw-inject").setAttribute("aria-checked", String(vp.injectSpeakerContext !== false));
      $("vp-sw-bypass").setAttribute("aria-checked", String(vp.bypassButton !== false));
      if (document.activeElement !== $("vp-sens")) $("vp-sens").value = vp.sensitivity || "standard";
      if (document.activeElement !== $("vp-reject")) $("vp-reject").value = vp.rejectAction || "flash";

      const admin = isAdmin();
      for (const id of ["vp-sw-enabled", "vp-sw-unknown", "vp-sw-inject", "vp-sw-bypass", "vp-sens", "vp-reject", "vp-add-member", "vp-test-btn", "vp-model-upload"]) {
        $(id).disabled = !admin || vpBusy;
      }

      $("vp-model-info").textContent = m.exists
        ? `${m.loaded ? "已加载" : "已就绪"} (${m.sizeMB} MB${m.dim ? `, ${m.dim}维` : ""})${m.error ? " · " + m.error : ""}`
        : `未找到模型文件（请上传 ONNX 到 data 分区）`;

      const enr = vp.enroll || {};
      const enrBox = $("vp-enroll-box");
      if (enr.active || enr.done || enr.error) {
        enrBox.hidden = false;
        const lines = [];
        if (enr.active) {
          lines.push(`正在录入【${enr.name}】声纹（${enr.step}/${enr.total}）${enr.listening ? " · 正在收音…" : ""}`);
          if (enr.prompt) lines.push(`提示：${enr.prompt}`);
        }
        if (enr.message) lines.push(enr.message);
        if (enr.error) lines.push(`错误：${enr.error}`);
        enrBox.textContent = lines.join("\n");
        enrBox.style.whiteSpace = "pre-line";
        if (enr.active) {
          const cancelBtn = el("button", "ghost danger", "取消录入");
          cancelBtn.type = "button";
          cancelBtn.style.marginTop = "6px";
          cancelBtn.onclick = () => vpAction({action: "enroll-cancel"});
          enrBox.append(document.createElement("br"), cancelBtn);
        }
      } else {
        enrBox.hidden = true;
      }

      const tst = vp.test || {};
      $("vp-test-cancel").hidden = !tst.active;
      const tstBox = $("vp-test-box");
      if (tst.active || tst.result || tst.error) {
        tstBox.hidden = false;
        const parts = [];
        if (tst.message) parts.push(tst.message);
        if (tst.error) parts.push("错误：" + tst.error);
        if (tst.result?.scores?.length) {
          parts.push(tst.result.scores.map(s => `${s.memberName}: ${Number(s.score).toFixed(3)}`).join(" | "));
          parts.push(tst.result.allowed ? "判定：允许对话" : `判定：拦截（${tst.result.reason || "未授权"}）`);
        }
        tstBox.textContent = parts.join("\n");
        tstBox.style.whiteSpace = "pre-line";
      } else {
        tstBox.hidden = true;
      }

      const list = $("vp-member-list");
      const mems = vp.members || [];
      const sig = JSON.stringify([admin, mems, enr.active]);
      if (list.dataset.sig !== sig) {
        list.dataset.sig = sig;
        if (mems.length === 0) {
          list.replaceChildren(el("li", "empty", "暂未添加成员。请先在下方添加成员姓名并录入声纹。"));
        } else {
          list.replaceChildren(...mems.map(mem => {
            const li = el("li");
            const info = el("div", "stack");
            const title = el("strong", "", mem.name);
            const sub = el("span", "meta", `${mem.enrolled ? `已录入 (${mem.sampleCount}/5)` : "待录入声纹"}${mem.note ? " · " + mem.note : ""}`);
            info.append(title, sub);

            const ctl = el("div", "bar");
            ctl.style.margin = "0";
            const allowLbl = el("span", "meta", mem.allowChat ? "允许对话" : "禁止对话");
            const sw = el("button", "sw");
            sw.type = "button";
            sw.setAttribute("role", "switch");
            sw.setAttribute("aria-checked", String(!!mem.allowChat));
            sw.disabled = !admin;
            sw.onclick = () => vpAction({action: "member-save", id: mem.id, name: mem.name, note: mem.note || "", allowChat: !mem.allowChat});

            const enrollBtn = el("button", "ghost", mem.enrolled ? "重录声纹" : "录入声纹");
            enrollBtn.type = "button";
            enrollBtn.disabled = !admin || enr.active || !m.exists;
            enrollBtn.onclick = () => vpAction({action: "enroll-start", id: mem.id});

            const delBtn = el("button", "ghost danger", "删除");
            delBtn.type = "button";
            delBtn.disabled = !admin;
            delBtn.onclick = () => {
              if (window.confirm(`确定删除成员「${mem.name}」的声纹数据吗？`)) {
                vpAction({action: "member-delete", id: mem.id});
              }
            };
            ctl.append(allowLbl, sw, enrollBtn, delBtn);
            li.append(info, ctl);
            return li;
          }));
        }
      }

      const logList = $("vp-log-list");
      const logs = vp.logs || [];
      if (logs.length === 0) {
        logList.replaceChildren(el("li", "empty", "暂无识别记录"));
      } else {
        logList.replaceChildren(...logs.map(entry => {
          const li = el("li");
          const ts = entry.timestamp ? new Date(entry.timestamp * 1000).toLocaleTimeString() : "";
          const who = entry.matched ? entry.memberName : "未注册访客";
          const txt = `${ts} · ${entry.source} · ${who} (${Number(entry.score).toFixed(2)}, ${entry.latencyMs}ms)`;
          const badge = el("span", entry.allowed ? "pill on" : "pill warn", entry.allowed ? "放行" : "拦截");
          li.append(el("span", "", txt), badge);
          return li;
        }));
      }
    }

    $("vp-sw-enabled").onclick = () => vpAction({action: "config", enabled: $("vp-sw-enabled").getAttribute("aria-checked") !== "true"});
    $("vp-sw-unknown").onclick = () => vpAction({action: "config", allowUnknown: $("vp-sw-unknown").getAttribute("aria-checked") !== "true"});
    $("vp-sw-inject").onclick = () => vpAction({action: "config", injectSpeakerContext: $("vp-sw-inject").getAttribute("aria-checked") !== "true"});
    $("vp-sw-bypass").onclick = () => vpAction({action: "config", bypassButton: $("vp-sw-bypass").getAttribute("aria-checked") !== "true"});
    $("vp-sens").onchange = () => vpAction({action: "config", sensitivity: $("vp-sens").value});
    $("vp-reject").onchange = () => vpAction({action: "config", rejectAction: $("vp-reject").value});
    $("vp-add-member").onclick = async () => {
      const name = $("vp-new-name").value.trim();
      const note = $("vp-new-note").value.trim();
      const allowChat = $("vp-new-allow").checked;
      if (!name) { toast("请输入成员姓名"); return; }
      const res = await vpAction({action: "member-save", name, note, allowChat});
      if (res) {
        $("vp-new-name").value = "";
        $("vp-new-note").value = "";
      }
    };
    $("vp-test-btn").onclick = () => vpAction({action: "test-start"});
    $("vp-test-cancel").onclick = () => vpAction({action: "test-cancel"});
    $("vp-model-upload").onclick = async () => {
      const file = $("vp-model-file").files[0];
      if (!file) { toast("请先选择 .onnx 声纹模型文件"); return; }
      $("vp-model-upload").disabled = true;
      $("vp-model-upload").textContent = "上传中…";
      try {
        const resp = await fetch("/api/voiceprint-model", {
          method: "POST",
          headers: {"Content-Type": "application/octet-stream", "X-CMCC-Request": "1"},
          body: file,
        });
        const data = await resp.json();
        if (!resp.ok) throw new Error(data.error || resp.statusText);
        renderVoiceprint(data);
        toast("声纹模型上传成功", true);
      } catch (err) {
        toast(err.message);
      } finally {
        $("vp-model-upload").textContent = "上传模型 (.onnx)";
        $("vp-model-upload").disabled = !isAdmin();
      }
    };

    every(1200, () => view === "voice" && !document.hidden && isAdmin(), async () => {
      if (vpBusy) return;
      try {
        renderVoiceprint(await boardRequest("voiceprint", undefined, 4000));
      } catch {}
    });
  }

  let wakeDirty = false, wakeSaving = false;
  for (const input of [wakeArea, wakeScoreInput, wakeThreshInput]) {
    input.addEventListener("input", () => { wakeDirty = true; });
  }
  wakeThreadsSelect.addEventListener("change", () => { wakeDirty = true; });
  wakeSave.onclick = async () => {
    if (wakeSaving) return;
    wakeSaving = wakeSave.disabled = true;
    wakeSave.textContent = t("s1.wakeSaving");
    try {
      const score = Number(wakeScoreInput.value);
      const threshold = Number(wakeThreshInput.value);
      const threads = Number.parseInt(wakeThreadsSelect.value, 10);
      const res = await boardRequest("wake-keywords", {
        text: wakeArea.value,
        score: Number.isFinite(score) ? score : undefined,
        threshold: Number.isFinite(threshold) ? threshold : undefined,
        threads: Number.isInteger(threads) ? threads : undefined,
      }, 10000);
      wakeDirty = false;
      if (res?.compiled != null) wakePreview.textContent = res.compiled;
      toast(t("s1.wakeSaved"));
      await refreshVoice();
    } catch (error) {
      toast(error.message);
    } finally {
      wakeSaving = false;
      wakeSave.textContent = t("s1.wakeSave");
      wakeSave.disabled = !isAdmin();
    }
  };

  const baseWakeState = wakeState;
  wakeState = function(data) {
    if (!data.board) return baseWakeState(data);
    if (miniS1Speaker) {
      paintSL1Indicator(wakeLeds, data.board.ringLights?.[0] || [0, 0, 0]);
      return;
    }
    if (sl1Speaker) {
      paintSL1Indicator(wakeLeds, data.board.indicatorRGB || [0, 0, 0]);
      return;
    }
    const modes = {listening:"wake", thinking:"think", speaking:"speak"};
    const lights = data.board.ringLights;
    const mode = modes[data.board.phase] ||
      (data.board.direction != null && lights?.some(rgb => rgb.some(v => v > 0)) ? "wake" : "");
    if (wakeRing.mode !== mode) wakeRing.since = performance.now() / 1000;
    wakeRing.mode = mode;
    const brightness = lights ? Math.max(1, ...lights.flat()) : 1;
    wakeRing.targets = wakeLeds.map(([seg, glow], index) => {
      const rgb = mode ? lights?.[index] : null;
      const strength = rgb ? Math.max(...rgb) : 0;
      if (!strength) return 0;
      const stroke = "rgb(" + rgb.map(value => Math.round(value * 255 / strength)).join(",") + ")";
      seg.style.stroke = glow.style.stroke = stroke;
      return strength / brightness;
    });
  };

  const baseRenderVoice = renderVoice;
  renderVoice = function(data) {
    baseRenderVoice(data);
    const status = data.board;
    if (!status) return;
    const phases = {
      idle: ["cmcc.speaker.waiting", "on"], muted: ["cmcc.speaker.muted", "warn"],
      listening: ["vc.listening", "live"], thinking: ["vc.thinking", "live"],
      speaking: ["vc.speaking", "live"], error: ["cmcc.speaker.error", "warn"],
    };
    const [label, cls] = phases[status.phase] || ["cmcc.speaker.offline", ""];
    setPill("vc-state", t(label), cls);
    const wakeLabel = $("vc-wake").previousElementSibling;
    delete wakeLabel.dataset.i18n;
    wakeLabel.textContent = status.wakeWord || DASH;
    setText("vc-hint", t("cmcc.speaker.hint"));
    if (status.direction == null) {
      setText("vc-beam", t(status.orientationReady ? "cmcc.speaker.noDirection" : "cmcc.speaker.uncalibrated"));
    } else if (status.proximity != null) {
      const proxKey = status.proximity >= 0.67 ? "s1.proxNear" : status.proximity >= 0.34 ? "s1.proxMid" : "s1.proxFar";
      setText("vc-beam", `${Math.round(status.direction) % 360}° · ${t(proxKey)} (${Math.round(status.proximity * 100)}%)`);
    }
    const ringAnyLit = Boolean(status.ringLights?.some(rgb => rgb?.some(value => value > 0)));
    const activeSector = status.direction == null ? -1 : Math.floor((((status.direction % 360) + 360) % 360) / 30);
    for (const [index, tile] of beamTiles.entries()) {
      // Angular sectors start at the bottom. The LED frame starts at the top.
      const rgb = status.ringLights?.[(index + BEAMS / 2) % BEAMS];
      const active = status.direction != null && (miniS1Speaker
        ? index === activeSector
        : ringAnyLit ? Boolean(rgb?.some(value => value > 0)) : index === activeSector);
      tile.bg.toggleAttribute("data-cmcc-voice-lit", active);
    }
    const map = status.microphoneMap;
    for (const [channel, {label, reading}] of micLevels.entries()) {
      const side = (s1Speaker || miniS1Speaker) && status.orientationReady ? map.indexOf(channel) : -1;
      label.textContent = side >= 0 ? t("cmcc.speaker." + micSides[side]) : t("cmcc.speaker.micChannel", [channel]);
      const level = status.microphoneDbfs?.[channel];
      reading.textContent = Number.isFinite(level) ? fix(level, 1) + " dBFS" : DASH;
    }
    if (selectedPosition == null && map) {
      selectPosition(Math.max(0, sl1Speaker ? status.axesSaved.indexOf(false) : map.indexOf(-1)));
    }
    let echoLabel = status.echoCancellation ? "cmcc.speaker.enabled" : "cmcc.speaker.noReference";
    if (s1Speaker) {
      const meter = status.wakeMeter;
      if (status.phase === "muted" || status.phase === "offline") echoLabel = label;
      else if (meter?.processingErrors || (meter?.referenceActive && !meter.echoActive)) echoLabel = "cmcc.speaker.echoError";
      else if (meter && !meter.referenceActive) echoLabel = "cmcc.speaker.echoStandby";
    }
    setText("cmcc-voice-echo", t(echoLabel));
    const profile = status.profile;
    const srcMap = {boot: "开机自动", manual: "手动测量", sweep: "扫频"};
    setText("cmcc-voice-calibration", profile
      ? `${profile.delayMs.toFixed(2)} ms · DRR ${profile.directToReverbDb.toFixed(1)} dB` +
        (profile.coherence ? ` · 相干 ${profile.coherence.toFixed(2)}` : "") +
        (profile.source ? ` (${srcMap[profile.source] || profile.source})` : "")
      : t("cmcc.speaker.uncalibrated"));
    if (s1Speaker && roomEqSummaryEl) {
      const eq = profile?.roomEqHalfDb;
      if (Array.isArray(eq) && eq.length >= 4) {
        const fmt = (h) => `${h > 0 ? "+" : ""}${(h / 2).toFixed(1)} dB`;
        const baseTag = status.roomBaseline ? "自定义基准" : "出厂基准";
        roomEqSummaryEl.textContent = `62Hz ${fmt(eq[1])} · 125Hz ${fmt(eq[2])} · 250Hz ${fmt(eq[3])}（${baseTag}）`;
      } else {
        roomEqSummaryEl.textContent = t("cmcc.speaker.uncalibrated");
      }
      if (profile?.mics?.length) {
        const stTxt = {ok: "正常", degraded: "偏弱", fault: "异常"};
        micHealthBox.textContent = "四麦健康体检：" + profile.mics.map(m =>
          `ch${m.channel} ${stTxt[m.status] || m.status} (${m.delayMs.toFixed(2)}ms, ${m.gainRelDb >= 0 ? "+" : ""}${m.gainRelDb.toFixed(1)}dB, 底噪${m.noiseFloorDb.toFixed(0)}dBFS)`
        ).join(" | ");
      } else {
        micHealthBox.textContent = "";
      }
      setBaseBtn.disabled = !isAdmin() || !profile?.bandsDb;
      resetBaseBtn.disabled = !isAdmin() || !status.roomBaseline;
      if (doaOffsetInput && document.activeElement !== doaOffsetInput) {
        const off = status.doaOffsetDeg || 0;
        doaOffsetInput.value = String(off);
        doaOffsetOut.textContent = (off > 0 ? "+" : "") + off + "°";
      }
      doaOffsetInput.disabled = !isAdmin();
      const cc = status.coveredCal || {};
      coveredStartBtn.disabled = !isAdmin() || !status.arrayReady || status.phase !== "idle" || !!cc.active;
      coveredCancelBtn.hidden = !cc.active;
      orientResetBtn.disabled = !isAdmin() || !!cc.active;
      if (cc.active || cc.done || cc.error) {
        coveredStatusEl.textContent = cc.error ? `错误：${cc.error}` : (cc.message || "");
      } else {
        coveredStatusEl.textContent = "";
      }
    }
    for (const [index, button] of positionButtons.entries()) {
      const side = t(button.dataset.i18n);
      const saved = sl1Speaker ? status.axesSaved?.[index] : map?.[index] >= 0;
      const title = saved ? side + " · " + t("cmcc.speaker.mapped") : side;
      if (button.textContent !== title) button.textContent = title;
    }
    calibrate.disabled = measuring || !isAdmin() || !status.arrayReady || status.phase !== "idle";
    measure.disabled = calibrate.disabled || selectedPosition == null;
    if (miniS1Speaker && !status.echoCancellation) calibrate.disabled = true;
    if (status.phase === "listening") setText("vc-wake", t("ago.now"));
    if (status.wakeEngine === "sherpa-onnx" && status.wakeKeywords) {
      wakeCard.hidden = false;
      const kw = status.wakeKeywords;
      if (!wakeDirty && !wakeCard.contains(document.activeElement)) {
        if (wakeArea.value !== (kw.text || "")) wakeArea.value = kw.text || "";
        if (kw.score != null) wakeScoreInput.value = String(kw.score);
        if (kw.threshold != null) wakeThreshInput.value = String(kw.threshold);
        if (kw.threads != null) wakeThreadsSelect.value = String(kw.threads);
      }
      wakePreview.textContent = kw.compiled || DASH;
      const d = kw.daemon;
      if (d?.error) {
        wakeStatusVal.textContent = d.error;
      } else if (d?.ready) {
        const base = t("s1.wakeReady", [d.keywordCount ?? 0, d.reloads ?? 0]);
        wakeStatusVal.textContent = d.threads ? `${base} · ${d.threads}T` : base;
      } else {
        wakeStatusVal.textContent = t("s1.wakeOffline");
      }
      wakeMatchVal.textContent = d?.lastMatch
        ? (d.matchSeq ? `${d.lastMatch} (#${d.matchSeq})` : d.lastMatch)
        : DASH;
      if (!status.orientationReady) {
        wakeLiveDoaVal.textContent = t("cmcc.speaker.uncalibrated");
      } else if (status.phase === "muted") {
        wakeLiveDoaVal.textContent = t("cmcc.speaker.muted");
      } else if (status.liveDoa) {
        wakeLiveDoaVal.textContent = formatDoaResult(status.liveDoa);
      } else {
        wakeLiveDoaVal.textContent = t("cmcc.speaker.noDirection");
      }
      const lastDoa = status.lastWakeDoa;
      if (lastDoa) {
        const kwTag = lastDoa.keyword
          ? (lastDoa.seq ? `${lastDoa.keyword} #${lastDoa.seq}` : lastDoa.keyword)
          : "";
        if (lastDoa.hasAngle) {
          const extra = [];
          if (lastDoa.litLeds > 0) extra.push(t("s1.doaLeds", [lastDoa.litLeds]));
          if (kwTag) extra.push(kwTag);
          wakeLastDoaVal.textContent = formatDoaResult(lastDoa, extra);
        } else {
          wakeLastDoaVal.textContent = kwTag
            ? `${t("s1.wakeDoaUnlocked")} · ${kwTag}`
            : t("s1.wakeDoaUnlocked");
        }
      } else {
        wakeLastDoaVal.textContent = DASH;
      }
      const editable = isAdmin() && !wakeSaving;
      wakeArea.disabled = wakeScoreInput.disabled = wakeThreshInput.disabled = wakeThreadsSelect.disabled = wakeSave.disabled = !editable;
    } else {
      wakeCard.hidden = true;
    }
  };
  const baseAssistantState = assistantState;
  assistantState = function() {
    if (!voiceNow?.board) return baseAssistantState();
    if (miniS1Speaker) return [t("mini.localWake"), voiceNow.board.phase === "offline" ? "warn" : "on"];
    if (!voiceNow.board.esphomeEnabled) return [t("com.off"), ""];
    return voiceNow.board.phase === "offline" ? [t("cmcc.speaker.offline"), "warn"] : ["Home Assistant", "on"];
  };
} else {
  const micCard = el("div", "card"), micHeading = el("h3", "ct");
  micHeading.dataset.i18n = "feature.voice";
  micCard.append(micHeading, micDetail, microphones);
  $("vc-listen").before(micCard);
}

if (sl1Speaker) {
  const baseRails = renderRails;
  renderRails = function(rails) {
    baseRails(rails.filter(rail => !["nominal", "input"].includes(rail.source)));
    function append(label, value) {
      const row = el("div");
      row.append(el("dt", "", t(label)), el("dd", "", value));
      $("rails").append(row);
    }
    for (const rail of rails.filter(rail => rail.source === "input"))
      append("cmcc.inputSupply", fix(rail.mv / 1000, 3) + " V");
  };
}
const macTerm = el("dt");
macTerm.dataset.i18n = "cmcc.mac";
const macValue = el("dd");
macValue.id = "wifi-mac";
$("wifi-ipv4").previousElementSibling.before(macTerm, macValue);

// These controls use capabilities shared by all CMCC playback paths.
for (const [key, en, zh, de] of [
  ["com.volume", "Volume", "音量", "Lautstärke"],
  ["com.mute", "Mute", "静音", "Stummschalten"],
  ["com.unmute", "Unmute", "取消静音", "Ton ein"],
  ["snd.ringNote", 'Change the volume indicator under <a href="#ring">Lights</a>.', '可在<a href="#ring">指示灯</a>中设置调节音量时的灯光。', 'Die Lautstärkeanzeige unter <a href="#ring">Licht</a> einstellen.'],
  ["snd.tone", "Tone", "音调", "Klang"],
  ["snd.toneNote", "Adjust the active preset without overwriting it.", "在当前均衡器预设上微调，保留原有曲线。", "Das gewählte Profil bleibt erhalten."],
  ["snd.initial", "Startup volume", "开机音量", "Startlautstärke"],
  ["snd.auto", "Default", "系统默认", "Standard"],
  ["snd.attenuation", "Maximum volume", "最大音量", "Maximale Lautstärke"],
  ["snd.keepAlive", "Keep audio open to reduce clicks", "保持音频输出，减少爆音", "Audiogerät offen halten"],
  ["snd.roomEnabled", "Room acoustic auto low-frequency EQ", "房间声学自动低频补偿 (Room EQ)", "Raumakustik Bass-EQ"],
  ["snd.bass", "Bass", "低音", "Bässe"], ["snd.mid", "Midrange", "中音", "Mitten"], ["snd.treble", "Treble", "高音", "Höhen"],
  ["snd.boost", "Loudness boost", "响度增强", "Lautstärke anheben"],
  ["snd.resetTone", "Reset tone", "重置音调", "Zurücksetzen"],
  ["wf.airplayNote", 'The speaker and your phone share a volume limit. See <a href="#sound">Sound</a>.', '手机和音箱同步调节音量。可在<a href="#sound">声音</a>中设置最大音量。', 'Die Lautstärkegrenze gilt auch für AirPlay.'],
  ["ov.next", "Next alarm or timer", "闹钟与计时器", "Wecker und Timer"],
  ["alarm.title", "Alarms and timer", "闹钟与计时器", "Wecker und Timer"],
  ["alarm.done", "Done", "完成", "Fertig"], ["alarm.none", "Not set", "未设置", "Nicht gestellt"],
  ["alarm.clock", "Device time", "设备时间", "Uhrzeit"], ["alarm.wait", "Waiting for network time", "等待网络校时", "Warte auf Netzwerkzeit"],
  ["alarm.time", "Time", "响铃时间", "Zeit"], ["alarm.repeat", "Repeat", "重复", "Wiederholen"],
  ["alarm.once", "Once", "单次", "Einmalig"], ["alarm.daily", "Daily", "每天", "Täglich"],
  ["alarm.weekdays", "Mon–Fri", "周一至周五", "Mo–Fr"], ["alarm.weekend", "Weekends", "周末", "Sa–So"],
  ["alarm.add", "Add", "添加", "Hinzufügen"], ["alarm.delete", "Delete", "删除", "Löschen"],
  ["alarm.minutes", "Timer (min)", "计时器（分钟）", "Timer (Min.)"], ["alarm.start", "Start", "开始", "Start"],
  ["alarm.cancel", "Cancel timer", "取消计时", "Abbrechen"], ["alarm.ringing", "Ringing", "正在响铃", "Klingelt"],
  ["alarm.stop", "Stop ringing", "停止响铃", "Ausschalten"], ["alarm.zone", "Time zone", "时区", "Zeitzone"],
  ["alarm.volume", "Alarm volume", "铃声音量", "Weckerlautstärke"],
  ["alarm.failed", "Could not save. Check for duplicate alarms or the limit of 12.", "保存失败，请检查是否重复或已达到 12 个闹钟上限。", "Speichern fehlgeschlagen. Maximal 12 verschiedene Wecker."],
]) {
  STRINGS.en[key] = en; STRINGS.zh[key] = zh; STRINGS.de[key] = de;
}
const soundControls = [];
function initSoundControls() {
  for (const [name, min, max, index] of [["attenuation", -30, 0], ["initial", 0, 100], ["keepAlive"], ["roomEnabled"],
        ["bass", -6, 6, 0], ["mid", -6, 6, 1], ["treble", -6, 6, 2], ["boost"]]) {
    const tone = index !== undefined || name === "boost";
    const row = el("li", "sound-control"), label = el("label");
    label.dataset.i18n = "snd." + name;
    const toggle = min == null, input = el(toggle ? "button" : "input", toggle ? "sw" : "");
    label.htmlFor = input.id = "sound-" + name;
    const output = el("output");
    output.htmlFor = input.id;
    const paint = () => {
      const n = Number(input.value);
      output.textContent = name === "initial" ? (n ? n + "%" : t("snd.auto")) : fmtDb(n);
    };
    row.append(label, input);
    if (toggle) {
      input.type = "button";
      input.setAttribute("role", "switch");
      input.onclick = () => setTuning(name, Number(input.getAttribute("aria-checked") !== "true"));
    } else {
      Object.assign(input, {type:"range", min, max, step:1});
      input.oninput = paint;
      input.onchange = () => setTuning(name, Number(input.value) * (name === "attenuation" ? -1 : 1));
      row.append(output);
    }
    $(tone ? "tone-controls" : "playback-controls").append(row);
    soundControls.push({name, tone, input, index, toggle, paint});
  }
  const reset = el("button");
  reset.id = "tone-reset";
  reset.dataset.i18n = "snd.resetTone";
  reset.onclick = () => setTuning("reset-tone");
  toneCard.querySelector(".ch").append(reset);
}
function renderSoundControls(panel, on) {
  toneCard.hidden = $("playback-controls").hidden = !panel;
  $("tone-reset").disabled = !on || !isAdmin();
  for (const {name, tone, input, index, toggle, paint} of soundControls) {
    input.disabled = !isAdmin() || !panel || (tone && !on);
    if (!panel || input.matches(":active")) continue;
    if (toggle) input.setAttribute("aria-checked", String(!!panel[name]));
    else {
      input.value = index != null ? panel.tone?.[index] || 0 : (panel[name] || 0) * (name === "attenuation" ? -1 : 1);
      paint();
    }
  }
}

let alarmBusy = false, alarmRevision = 0, latestClock;
const twoDigits = n => String(n).padStart(2, "0");
for (let minutes = -720; minutes <= 840; minutes += 15) {
  const offset = Math.abs(minutes);
  $("alarm-zone").add(new Option(`UTC${minutes < 0 ? "−" : "+"}${twoDigits(Math.floor(offset / 60))}:${twoDigits(offset % 60)}`, minutes));
}
function alarmSettingsForm(settings) {
  $("alarm-zone").value = settings.offset;
  $("alarm-volume").value = settings.volume;
  $("alarm-volume").oninput();
}
function renderAlarms(clock) {
  const entries = clock.settings.entries || [];
  const seconds = clock.seconds;
  const countdown = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60].map(twoDigits).join(":");
  const value = clock.ringing ? t("alarm.ringing") : clock.timerFirst ? countdown : clock.next ||
    (!clock.clockReady && entries.length ? t("alarm.wait") : t("alarm.none"));
  setTile("t-next", value, clock.ringing ? "warn" : entries.length || seconds ? "on" : "");
  setText("alarm-clock", clock.clockReady ? `${t("alarm.clock")} · ${clock.clock}` : t("alarm.wait"));
  $("alarm-stop").hidden = !clock.ringing;
  $("timer-active").hidden = !seconds;
  $("timer-start").hidden = !!seconds;
  setText("timer-left", countdown);
  if (!latestClock || JSON.stringify(entries) !== JSON.stringify(latestClock.settings.entries) || latestClock.lang !== lang) {
    $("alarm-list").replaceChildren(...entries.map(({at, repeat}) => {
      const row = el("li"), del = el("button", "ghost danger", t("alarm.delete"));
      del.onclick = () => alarmCommand({action:"delete", at, repeat});
      row.append(el("strong", "", at), el("span", "muted", t("alarm." + repeat)), del);
      return row;
    }));
  }
  if (!latestClock) alarmSettingsForm(clock.settings);
  if (clock.ringing && !latestClock?.ringing && !$("alarm-dialog").open && !document.querySelector("dialog[open]")) openAlarms(clock);
  latestClock = {...clock, lang};
}
function openAlarms(clock) {
  if (clock) alarmSettingsForm(clock.settings);
  setText("alarm-message", "");
  $("alarm-dialog").showModal();
}
async function alarmCommand(command) {
  if (alarmBusy) return;
  alarmRevision++;
  alarmBusy = true;
  try {
    const clock = await boardRequest("alarms", command);
    renderAlarms(clock);
    setText("alarm-message", command.action === "settings" ? t("com.saved") : "");
  } catch (err) { setText("alarm-message", t("alarm.failed")); }
  finally { alarmBusy = false; alarmRevision++; expires = 0; }
}
$("t-next").onclick = e => { e.preventDefault(); openAlarms(latestClock); };
$("alarm-close").onclick = () => $("alarm-dialog").close();
$("alarm-volume").oninput = () => setText("alarm-percent", $("alarm-volume").value + "%");
$("alarm-add").onsubmit = e => { e.preventDefault(); alarmCommand({action:"add", at:$("alarm-at").value, repeat:$("alarm-repeat").value}); };
$("timer-start").onsubmit = e => { e.preventDefault(); alarmCommand({action:"timer", seconds:Number($("timer-minutes").value)*60}); };
$("timer-cancel").onclick = () => alarmCommand({action:"cancel"});
$("alarm-stop").onclick = () => alarmCommand({action:"stop"});
$("alarm-settings").onsubmit = e => { e.preventDefault(); alarmCommand({action:"settings", offset:Number($("alarm-zone").value), volume:Number($("alarm-volume").value)}); };

const castDefaults = {"airplay.name":"AirPlay","dlna.name":"DLNA","ntp.server":"ntp.aliyun.com"};
const tuningCard = $("sd-dsp").closest(".card");
const resetTrims = $("eq-flat");
const toneCard = resetTrims.closest(".card");
const eqSwitch = el("button", "sw");
eqSwitch.type = "button";
eqSwitch.setAttribute("role", "switch");
eqSwitch.dataset.i18nAria = "feature.dsp";
tuningCard.id = "speaker-equalizer";
tuningCard.classList.add("first");
tuningCard.querySelector("[data-switch=dsp]").replaceWith(eqSwitch);
const profiles = el("div", "eq-profiles");
const eqProfiles = new Map();
for (const id of ["factory","custom","pop","dance","blues","classical","jazz","slow","electronic","rock","country","vocal","soft"]) {
  const button = el("button");
  button.type = "button";
  button.dataset.i18n = "eq." + id;
  button.onclick = () => setTuning("profile", undefined, id);
  eqProfiles.set(id, button);
  profiles.append(button);
}
const eqBank = el("div", "eq-bank");
const eqScale = el("div", "eq-scale");
eqScale.setAttribute("aria-hidden", "true");
const maxBandDb = 15;
const minBandDb = -maxBandDb;
const gainTop = db => ((maxBandDb - db) / (maxBandDb - minBandDb) * 100) + "%";
eqBank.style.setProperty("--zero-position", gainTop(0));
for (let db = maxBandDb; db >= minBandDb; db -= 5) {
  const mark = el("span", "", db > 0 ? "+" + db : String(db));
  mark.style.top = gainTop(db);
  eqScale.append(mark);
}
eqBank.append(el("small", "eq-unit", "dB"), eqScale);
const faders = [];
function addEQFaders(bands) {
  eqBank.style.setProperty("--eq-band-count", bands.length);
  for (const band of [...bands].sort((a, b) => a.hz - b.hz)) {
    const freq = band.hz >= 1000 ? band.hz / 1000 + " kHz" : band.hz + " Hz";
    const column = el("label", "eq-band");
    const gain = el("output");
    const rail = el("span", "eq-rail");
    const input = el("input");
    Object.assign(input, {type:"range", min:minBandDb, max:maxBandDb, step:0.5, value:band.db});
    input.id = "eq-" + band.hz;
    input.setAttribute("aria-orientation", "vertical");
    input.setAttribute("aria-label", freq);
    gain.htmlFor = input.id;
    const paint = () => {
      const value = Number(input.value);
      gain.textContent = fmtDb(value).replace(" dB", "");
      input.setAttribute("aria-valuetext", fmtDb(value));
      rail.style.setProperty("--gain-top", gainTop(value));
    };
    input.oninput = () => {
      paint();
      scheduleTuning("band", Math.round(Number(input.value) * 2), String(band.hz));
    };
    input.onchange = flushTuning;
    const label = el("span", "eq-freq", freq.split(" ")[0]);
    label.append(el("small", "", freq.split(" ")[1]));
    rail.append(input);
    column.append(gain, rail, label);
    eqBank.append(column);
    paint();
    faders.push({band, index:bands.indexOf(band), input, paint});
  }
}

const tuningFooter = el("div", "eq-footer");
tuningFooter.append(resetTrims);
tuningCard.append(profiles, eqBank, tuningFooter);
$("view-sound").querySelector(".col").append(toneCard);
toneCard.classList.remove("first");
initSoundControls();

let tuningRevision = 0, tuningWrites = 0, tuningTimer, pendingTuning, lastTuning;
let tuningQueue = Promise.resolve();
function renderSpeakerTuning(panel) {
  lastTuning = panel;
  const available = hasSpeakerTrims(panel);
  if (available && !faders.length)
    addEQFaders(panel.hz.map(hz => ({hz, db:0})));
  eqBank.hidden = !available;
  const on = available && panel.enabled;
  renderSoundControls(panel, on);
  const profile = panel?.profile;
  eqSwitch.disabled = !available || !isAdmin();
  eqSwitch.setAttribute("aria-checked", String(on));
  for (const [id, button] of eqProfiles) {
    button.hidden = id === "soft" && profile !== "soft";
    button.setAttribute("aria-pressed", String(available && profile === id));
    button.disabled = !on || !isAdmin();
  }
  resetTrims.hidden = !available || !isAdmin();
  resetTrims.disabled = !on;
  for (const {band, index, input, paint} of faders) {
    input.disabled = !on || !isAdmin();
    if (!available || pendingTuning?.id === String(band.hz)) continue;
    input.value = panel.halfDB[index] / 2;
    paint();
  }
}
function setTuning(name, value, id) {
  if (pendingTuning) flushTuning();
  tuningWrites++;
  tuningRevision++;
  tuningQueue = tuningQueue.then(async () => {
    try {
      lastTuning = await boardRequest("user-eq", {name, value, id});
    } catch (err) { toast(err.message); }
    finally {
      tuningWrites--;
      tuningRevision++;
      expires = 0;
      if (!tuningWrites) renderSpeakerTuning(lastTuning);
    }
  });
  return tuningQueue;
}
function flushTuning() {
  clearTimeout(tuningTimer);
  tuningTimer = null;
  if (!pendingTuning) return;
  const {name, value, id} = pendingTuning;
  pendingTuning = null;
  setTuning(name, value, id);
}
function scheduleTuning(name, value, id) {
  if (pendingTuning && pendingTuning.id !== id) flushTuning();
  pendingTuning = {name, value, id};
  if (!tuningTimer) tuningTimer = setTimeout(flushTuning, 120);
}
eqSwitch.onclick = () => setTuning("enabled", eqSwitch.getAttribute("aria-checked") === "true" ? 0 : 1);
function resetSpeakerTuning() { return setTuning("reset", 0); }
renderSpeakerTuning(null);

// The board reports whether its speaker EQ is available.
const baseServicePill = svcPill;
svcPill = function (id, name, enabled, running) {
  if (name !== "dsp") return baseServicePill(id, name, enabled, running);
  const eqOn = running && lastTuning?.enabled;
  const label = t(eqOn ? "cmcc.eqReady" : running ? "com.off" : "cmcc.eqUnavailable");
  setTile("t-dsp", label, eqOn ? "on" : "");
  $(id).textContent = label;
  $(id).hidden = running && isAdmin();
};
TEXT.push("hostname");
const airplayCard = document.querySelector('[data-switch="airplay"]').closest(".card");
delete airplayCard.dataset.optional;
const airplayStatus = el("span", "pill");
const airplaySwitch = airplayCard.querySelector("[data-switch]");
airplaySwitch.before(airplayStatus);
airplaySwitch.dataset.pill = "";
document.querySelector('#view-bluetooth [data-rows^="name:device"]').dataset.rows = "bluetooth.name bluetooth.pair_seconds bluetooth.sound";
const dlnaCard = el("div", "card");
const dlnaHeader = el("div", "ch");
const dlnaTitle = el("h3", "ct", "DLNA / UPnP");
const dlnaStatus = el("span", "pill");
const dlnaInfo = el("p", "muted");
dlnaInfo.dataset.i18n = "cmcc.dlnaInfo";
const dlnaSwitch = el("span", "hsw");
dlnaSwitch.dataset.switch = "dlna";
dlnaSwitch.dataset.pill = "";
dlnaTitle.prepend(airplayCard.querySelector(".ct svg").cloneNode(true));
const dlnaRows = el("ul", "rows");
dlnaRows.dataset.rows = "dlna.name";
dlnaHeader.append(dlnaTitle, dlnaStatus, dlnaSwitch);
dlnaCard.append(dlnaHeader, dlnaInfo, dlnaRows);
airplayCard.after(dlnaCard);

const timeCard=el("div","card");
const timeTitle=el("h3","ct");
timeTitle.dataset.i18n="cmcc.networkTime";
const timeValue=el("p","muted");
const timeSettings=el("ul","rows");
timeSettings.dataset.rows="ntp.server";
timeCard.append(timeTitle,timeValue,timeSettings);
$("sys-uptime").closest(".card").after(timeCard);

const micTile = $("t-mic");
micTile.setAttribute("role", "switch");
micTile.setAttribute("aria-disabled", "true");
micTile.onclick = () => {
  if (micTile.getAttribute("aria-disabled") === "false") boardMic.click();
};
micTile.onkeydown = (event) => {
  if (event.key !== "Enter" && event.key !== " ") return;
  event.preventDefault();
  if (!event.repeat) micTile.click();
};

for (const [key, en, zh] of [
  ["snd.flat", "Reset custom EQ", "重置自定义"],
  ["feature.dsp", "Equalizer", "均衡器"],
  ["eq.factory", "Factory", "原厂"],
  ["eq.vocal", "Vocals", "人声"],
  ["eq.pop", "Pop", "流行"],
  ["eq.rock", "Rock", "摇滚"],
  ["eq.dance", "Dance", "舞曲"],
  ["eq.blues", "Blues", "蓝调"],
  ["eq.classical", "Classical", "古典"],
  ["eq.jazz", "Jazz", "爵士"],
  ["eq.slow", "Slow songs", "慢歌"],
  ["eq.electronic", "Electronic", "电子乐"],
  ["eq.country", "Country", "乡村"],
  ["eq.soft", "Soft (legacy)", "柔和（旧版）"],
  ["eq.custom", "Custom", "自定义"],
  ["cmcc.inputSupply", "Input voltage", "输入电压"],
  ["snd.dspNote", "Adjust ten bands over factory tuning, from −15 to +15 dB.", "在原厂调音上微调十个频段，每段可调 −15 至 +15 dB。"],
  ["cmcc.eqReady", "Ready", "就绪"],
  ["cmcc.eqUnavailable", "EQ unavailable", "均衡器不可用"],
  ["feature.voice", "Microphones", "麦克风"],
  ["cmcc.mac", "Wi-Fi MAC address", "无线 MAC 地址"],
  ["cmcc.mic.ready", "Six microphones ready", "六麦就绪"],
  ["cmcc.mic.pdm", "PDM microphones ready", "PDM 麦克风就绪"],
  ["cmcc.mic.capturing", "Recording", "正在采集"],
  ["cmcc.mic.absent", "Array unavailable", "阵列不可用"],
  ["cmcc.mic.muted", "Muted", "已静音"],
  ["cmcc.dlnaInfo", "Stream MP3 and WAV from a DLNA controller on the same network.", "通过同一局域网中的 DLNA 应用投放 MP3 或 WAV。"],
  ["cmcc.networkTime", "Network time", "网络校时"],
  ["ntp.server", "NTP server", "NTP 服务器"],
  ["ntp.server:help", "Hostname or IP address", "填写服务器域名或 IP 地址"],
  ["airplay.name", "Receiver name", "接收名称"],
  ["airplay.name:help", "Name shown in AirPlay. Changing it restarts the receiver.", "在 AirPlay 列表中显示。修改后会重启接收器。"],
  ["dlna.name", "Receiver name", "接收名称"],
  ["dlna.name:help", "Name shown to UPnP controllers. Changing it restarts the receiver.", "在 DLNA 投放应用中显示。修改后会重启接收器。"],
  ["feature.airplay", "AirPlay", "AirPlay"],
  ["feature.dlna", "DLNA / UPnP", "DLNA / UPnP"],
  ["wf.airplay","Stream from an iPhone, iPad or Mac on this network.","通过同一局域网中的 iPhone、iPad 或 Mac 投放音乐。"],
  ["bluetooth.name", "Bluetooth name", "蓝牙名称"],
  ["cfg.reset", "Restore default", "恢复默认"],
  ["cmcc.ready", "Ready", "就绪"],
  ["cmcc.offline", "Stopped", "未运行"],
  ["cmcc.absent", "Not installed", "未安装"],
  ["cmcc.playing", "Playing", "正在播放"],
  ["cmcc.paused", "Paused", "已暂停"],
  ["cmcc.loading", "Loading", "正在缓冲"],
  ["ov.clock", "Device time (local time zone)", "设备时间（本地时区）"],
  ["ov.temps", "Temperatures", "温度"],
  ["ov.rails", "Power rails", "供电电压"],
  ["ov.cores", "Cores, MHz", "核心频率（MHz）"],
  ["ov.max", "Maximum", "最高频率"],
  ["ov.governor", "Governor", "调频策略"],
  ["ov.memory", "Memory", "内存"],
  ["ov.load", "Load", "系统负载"],
  ["ov.used", "Used", "已用"],
  ["ov.total", "Total", "总量"],
  ["ov.uptime", "Uptime", "运行时间"],
  ["ov.usb", "USB network", "USB 网络"],
  ["ov.rx", "Receive", "接收速率"],
  ["ov.tx", "Transmit", "发送速率"],
  ["ov.rxTotal", "Total received", "累计接收"],
  ["ov.txTotal", "Total sent", "累计发送"],
  ["pl.play", "Play", "播放"],
  ["pl.pause", "Pause", "暂停"],
  ["cmcc.lyrics", "Lyrics", "歌词"],
  ["cmcc.no-prev", "No earlier track from this sender", "音箱还没有这部手机的上一首"],
  ["cmcc.no-next", "No next track queued by the sender", "手机尚未向音箱提供下一首"],
  ["pl.prev", "Previous track", "上一首"],
  ["pl.next", "Next track", "下一首"],
  ["pl.stop", "Stop", "停止"],
  ["cmcc.clockWait", "Waiting for network time", "等待网络校时"],
  ["pl.nothing", "Nothing playing", "当前无播放"],
  ["pl.idle", "Idle", "空闲"],
]) {
  STRINGS.en[key] = en;
  STRINGS.zh[key] = zh;
}

function renderReceivers(media) {
  for (const [key, badge] of [["airplay", airplayStatus], ["dlna", dlnaStatus]]) {
    const state = media?.[key]?.state || "offline";
    badge.textContent = t("cmcc." + state);
    badge.classList.toggle("on", ["ready", "playing", "paused"].includes(state));
  }
}
const baseSensors = renderSensors;
renderSensors = function(s) {
  baseSensors(s);
  const status = s.mic === "absent" ? "absent" : s.mic_muted ? "muted" : s.mic;
  const pdmMic = s.model === "CMCC-S1" || miniS1Speaker;
  const text = t("cmcc.mic." + (pdmMic && status === "ready" ? "pdm" : status || "absent"));
  setTile("t-mic", text, status === "muted" ? "warn" : status === "absent" ? "" : "on");
  const enabled = !s.mic_muted;
  const available = s.mic && s.mic !== "absent" && s.mic_muted != null;
  const interactive = available && isAdmin();
  micTile.tabIndex = interactive ? 0 : -1;
  micTile.setAttribute("aria-disabled", String(!interactive || micBusy));
  micTile.setAttribute("aria-checked", String(available && enabled));
  micTile.querySelector("b").textContent = available ? t(enabled ? "com.on" : "com.off") : text;
  micTile.title = text;
  setText("lr-mic", text);
  micDetail.textContent = text + (pdmMic || status === "absent" ? "" : " · 2 × ES7210");
};

const baseSystem = renderSystem;
renderSystem = function(s) {
  baseSystem(s);
  const stamp = s.time >= 1577836800
    ? new Date(s.time * 1000).toLocaleString(lang, {timeZoneName:"short", hour12:false})
    : t("cmcc.clockWait");
  setText("clock", stamp);
  timeValue.textContent=stamp;
};

let boardRemote;
let overviewCommandPending = false;
const overviewControls = el("div", "p-ctl");
overviewControls.id = "np-controls";
overviewControls.setAttribute("role", "group");
overviewControls.setAttribute("aria-labelledby", "np-title");
$("np-toggle").closest(".np").after(overviewControls);
for (const key of ["prev", "toggle", "next", "stop"]) {
  const button = key === "toggle" ? $("np-toggle") : $("p-" + key).cloneNode(true);
  button.id = "np-" + key;
  overviewControls.append(button);
}
const trackLyrics = document.createElement("details");
const lyricsLabel = document.createElement("summary");
const lyricsText = el("div", "meta");
lyricsText.style.whiteSpace = "pre-wrap";
trackLyrics.append(lyricsLabel, lyricsText);
trackLyrics.hidden = true;
overviewControls.before(trackLyrics);
const mediaNames = {airplay:"AirPlay", bluetooth:"Bluetooth", dlna:"DLNA"};
const baseStats = renderStats;
renderStats = function(s) {
  const media = Object.entries(s.media || {});
  boardRemote = media.find(([,r]) => r.state === "playing") ||
    (!s.player.id && media.find(([,r]) => r.state === "paused"));
  baseStats(s);
  renderReceivers(s.media);
};
// Apply the overview state even when an independent library refresh completes.
const baseTransport = renderTransport;
renderTransport = function() {
  baseTransport();
  const locked = !isAdmin();
  const dlna = boardRemote?.[0] === "dlna" ? boardRemote[1] : null;
  for (const [id, available] of [["prev", dlna?.canPrevious], ["next", dlna?.canNext]]) {
    const button = $("np-" + id);
    const canSkip = dlna ? !!available : !!boardRemote || (player.source ? player.count > 1 : songs.length > 1);
    button.disabled = locked || !canSkip;
    button.title = dlna && !canSkip ? t("cmcc.no-" + id) : t("pl." + id);
  }
  const lyrics = boardRemote?.[1]?.lyrics || "";
  trackLyrics.hidden = !lyrics;
  if (lyricsText.textContent !== lyrics) {
    trackLyrics.open = false;
    lyricsText.textContent = lyrics;
  }
  lyricsLabel.textContent = t("cmcc.lyrics");
  $("np-stop").disabled = locked || (!boardRemote && player.id == null);
  $("np-toggle").disabled = locked || (!boardRemote && !songs.length && player.id == null);
  if (!boardRemote) return;
  const [name, r] = boardRemote;
  const source = mediaNames[name];
  setText("np-title", r.title || source);
  $("np-title").classList.remove("muted");
  setText("np-sub", [r.artist, source, t("cmcc." + r.state)].filter(Boolean).join(" · "));
  const b = $("np-toggle");
  const playing = r.state === "playing";
  setIcon(b, playing ? "pause" : "play");
  b.title = t(playing ? "pl.pause" : "pl.play");
  b.setAttribute("aria-label", b.title);
};
overviewControls.addEventListener("click", async (event) => {
  const button = event.target.closest("button");
  if (!button || button.disabled) return;
  event.stopImmediatePropagation();
  if (overviewCommandPending) return;
  const key = button.id.slice(3);
  overviewCommandPending = true;
  try {
    if (boardRemote) {
      const [name, r] = boardRemote;
      const action = {prev:"Previous", next:"Next", stop:"Stop", toggle:r.state === "playing" ? "Pause" : "Play"}[key];
      await boardRequest("remote-playback", {name, id:action});
    } else if (key === "toggle") {
      await togglePlay();
    } else {
      await playerCommand(key);
    }
    expires = 0;
    await refreshStats();
  } catch (e) { toast(e.message); }
  finally {
    overviewCommandPending = false;
  }
}, true);

if (!s1Speaker) $("log-src").querySelector('[value="previous"]').remove();
if (!sharedVoice) {
  for (const item of document.querySelectorAll('[data-view="home"]')) item.hidden = true;
  VIEWS.splice(VIEWS.indexOf("home"), 1);
}
for (const [key, en, zh, de] of [
  ["report.save", "Save snapshot", "保存现场", "Momentaufnahme speichern"],
  ["report.export", "Download diagnostics", "下载诊断报告", "Diagnose herunterladen"],
  ["report.access", "Set a Web password and sign in, or use USB.", "请设置 Web 密码并登录，或通过 USB 连接。", "Web-Passwort einrichten und anmelden oder USB verwenden."],
  ["report.failed", "Check login and free space.", "请检查登录状态和数据分区剩余空间。", "Anmeldung und Speicherplatz prüfen."],
  ["bk.text", "Volume and light settings", "音量与灯光设置", "Lautstärke und Licht"],
  ["sto.lead", "Speaker preferences", "音箱偏好设置", "Lautsprechereinstellungen"],
]) {
  STRINGS.en[key] = en; STRINGS.zh[key] = zh; STRINGS.de[key] = de;
}
function showReportAccess() {
  const allowed = !!auth?.reports;
  $("report-access").hidden = allowed;
  for (const button of $("report-actions").querySelectorAll("button"))
    button.disabled = !allowed || button.dataset.busy === "1";
}
$("report-actions").addEventListener("click", async event => {
  const button = event.target.closest("button");
  if (!button || button.disabled) return;
  button.dataset.busy = "1";
  button.disabled = true;
  try {
    if (button.id === "report-save") {
      await boardRequest("diagnostics-save", {}, 15000);
      toast(t("com.saved"), true);
    } else {
      const response = await fetch("/api/diagnostics", {method: "POST", headers: {"X-CMCC-Request": "1"}, signal: AbortSignal.timeout(15000)});
      if (!response.ok) throw new Error();
      saveText("cmcc-diagnostics.txt", await response.text());
    }
  } catch { toast(t("report.failed")); }
  finally { delete button.dataset.busy; showReportAccess(); }
});

initNetworkMusic();
if (s1Speaker && typeof initVoiceAssistantPage === "function") initVoiceAssistantPage();
if (s1Speaker && typeof initSpeedtestPage === "function") initSpeedtestPage();
start();

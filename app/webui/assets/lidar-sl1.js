// SPDX-License-Identifier: GPL-2.0-only
// Adapt the upstream controller's data contract without rebuilding its views.
"use strict";
const onSetupAP = location.hostname === "192.168.76.1";
async function boardRequest(action, body, timeout = 8000) {
  const options = { signal: AbortSignal.timeout(timeout), cache: "no-store" };
  if (body !== undefined)
    Object.assign(options, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-SL1-Request": "1" },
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

// One board snapshot can serve several simultaneous upstream widgets.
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
const sl1Buildroot = document.title === "CMCC-SL1";
const miniS1Speaker = document.title === "MINI-S1";
const sharedVoice = s1Speaker || sl1Buildroot;
const sharedRing = sharedVoice || miniS1Speaker;
const sharedFirmware = sharedVoice || miniS1Speaker;
function cmccS1Top(parent, scale) {
  const id = "cmcc-s1-" + echoes++;
  const cover = parent.appendChild(svg("g", {
    class: "echo cmcc-s1-top",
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
  const id = "cmcc-sl1-" + echoes++;
  const cover = parent.appendChild(svg("g", {class: "echo cmcc-sl1-top",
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
if (sl1Buildroot) echoTop = cmccSL1Top;
if (s1Speaker || miniS1Speaker) echoTop = cmccS1Top;

let sl1FactoryIdle = true;
function paintSL1Indicator(nodes, rgb) {
  const peak = Math.max(...rgb);
  // The SL1 diffuser looks pale blue at its factory idle PWM (28 on each channel).
  const factoryIdle = sl1Buildroot && sl1FactoryIdle && peak > 0 && peak <= 28 && rgb.every(v => v === peak);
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
if (sl1Buildroot) renderRing = frame => paintSL1Indicator(leds, frame[0] || [0, 0, 0]);
const sl1FactoryBands = [
  {slot: 1, hz: 250, db: -5, q: 1.2},
  {slot: 2, hz: 140, db: -6, q: 2.5},
  {slot: 4, hz: 1700, db: -13, q: 2},
  {slot: 5, hz: 5000, db: -4, q: 5},
  {slot: 6, hz: 10000, db: -4, q: 3},
  {slot: 7, hz: 3000, db: 1.5, q: 1.5},
];
function hasSpeakerTrims(panel) {
  if (sharedVoice) return !!panel?.hz?.length && panel.hz.length === panel.halfDB?.length;
  const bands = sl1FactoryBands;
  return Number.isInteger(panel?.eqMode) && !!bands?.length && panel.peq?.length === bands.length;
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
  const revision = tuningRevision;
  const [s, metrics] = await Promise.all([
    snapshot(),
    boardRequest("telemetry", {}),
  ]);
  const speakerTuning = sharedVoice ? s.userEQ : s.panel;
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
  if (sl1Buildroot && rgb) sl1FactoryIdle = rgb.every(v => v === 28);
  if (rgb && document.activeElement !== boardColor)
    boardColor.value = "#" + rgb.map((n) => n.toString(16).padStart(2, "0")).join("");
  const micMuted = s.audio?.micMuted ?? s.panel?.muted;
  if (micMuted != null) {
    boardMic.textContent = t(micMuted ? "sl1.unmuteMic" : "sl1.muteMic");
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
    release: (s1Speaker || miniS1Speaker ? s.model : "SL1") + " Linux",
    kernel: s.kernel,
    uptime: s.uptime,
    volume: s.audio ? { percent: s.audio.percent, muted: s.audio.mediaMuted }
      : p && { percent: p.sliderPercent, muted: p.mediaMuted },
    dsp: hasSpeakerTrims(speakerTuning),
    player: playerState(s),
    mic_muted: micMuted,
    mic: s.mic,
    media: s.media,
    ring: (sl1Buildroot || miniS1Speaker) && performance.now() - liveRingFrameAt < 2000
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
      usb: location.hostname === s.usbIP,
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
    zigbee: { enabled: false, bridge: false },
    thread: { enabled: false, agent: null },
  };
}
const unsupported = () =>
  lang === "zh" ? "SL1 尚未适配此功能" : "Not available on SL1";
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
      return boardRequest("wifi-join", { name, password }, 35000);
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
      const settings = [{feature:"bluetooth",key:"name",value:bt.saved,default:prefs.defaultName || "CMCC SL1",allowed:"label",description:"Bluetooth name"}];
      for (const [name, fallback] of Object.entries(castDefaults)) {
        const [feature, key] = name.split(".");
        if (prefs[feature + "Installed"] === false) continue;
        settings.push({feature, key, value:prefs[name], default:feature === "ntp" ? fallback : prefs.defaultName || fallback,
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
      if (sharedVoice && key === "unset" && ["bluetooth.name", "airplay.name", "dlna.name"].includes(value)) {
        const prefs = await boardRequest("receiver-settings", {});
        return value === "bluetooth.name" ? boardRequest("bt-name", {name:prefs.defaultName})
          : boardRequest("set-receiver", {id:value, name:prefs.defaultName}, 18000);
      }
      if (sharedRing && Object.hasOwn(s1RingDefaults, value))
        return boardRequest("set-ring", {id:value, name:key === "set" ? post.body : s1RingDefaults[value]});
      if (value === "bluetooth.name")
        return boardRequest("bt-name", {name:key === "set" ? post.body : "CMCC SL1"});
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
    case "voice_key":
      return { set: false };
    case "models":
      return { available: [], busy: false };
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
fileUrl = (path) => "/api/preview?path=" + encodeURIComponent(path);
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
  ["sl1.accept", 1],
  ["sl1.decline", 0],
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
    pairInput.hidden ? t("sl1.compare") : t("sl1.enter"),
  ]
    .filter(Boolean)
    .join(" · ");
}

const boardMic = el("button"),
  boardColor = el("input");
boardColor.type = "color";
boardColor.id = "sl1-colour";
const colourLabel = el("label");
colourLabel.htmlFor = boardColor.id;
colourLabel.dataset.i18n = "sl1.led";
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
      device: "CMCC SL1",
      version: 2,
      level: p.percent,
      rgb: p.rgb,
    };
    const url = URL.createObjectURL(
      new Blob([JSON.stringify(backup, null, 2)], { type: "application/json" }),
    );
    const a = el("a");
    a.download = "sl1-panel.json";
    a.href = url;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 3000);
  } catch (e) {
    toast(e.message);
  }
};
importData = async function (file) {
  try {
    if (file.size > 1024) throw new Error("Invalid SL1 backup");
    const b = JSON.parse(await file.text());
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
      throw new Error("Invalid SL1 backup");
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
  if (!card || card.dataset.sl1Pending) return;
  card.dataset.sl1Pending = "1";
  const badge = el("span", "pill", t("sl1.pending"));
  badge.dataset.i18n = "sl1.pending";
  (card.querySelector(".ch") || card).append(badge);
  for (const control of card.querySelectorAll(
    "button,input,select,textarea, a.btn",
  )) {
    control.disabled = true;
    control.inert = true;
  }
}
refreshFireos = async () => {
  unavailableCard($("fireos-card"));
};
refreshUpdate = async () => {
  if (!sharedFirmware) unavailableCard($("upd-card"));
  unavailableCard($("data-card"));
  $("upd-load").hidden = $("data-load").hidden = true;
  if (sharedFirmware && view === "system" && isAdmin()) await refreshS1Firmware();
};

let firmwareUploadBusy = false;

async function refreshS1Firmware() {
  const button = $("s1-firmware-refresh");
  if (button.disabled) return;
  button.disabled = true;
  setText("s1-firmware-error", "");
  try {
    const status = await boardRequest("firmware-status");
    setText("s1-firmware-kernel", status.kernel || DASH);
    setText("s1-firmware-boot", t("s1.firmware." + status.bootMode) + (status.slot ? " · " + status.slot : ""));
    for (const name of ["boot", "system", "data"])
      setText("s1-firmware-" + name + "-size", fmtBytes(status.partitions[name]));
    setText("s1-firmware-settings", t(status.settingsPersistent ? "s1.firmware.data" : "s1.firmware.temporary"));
    if ((sl1Buildroot || miniS1Speaker) && !firmwareUploadBusy) {
      const uploadReady = miniS1Speaker ? status.upgrade?.signedUpload : status.upgrade?.installReady;
      $("s1-firmware-file").disabled = !uploadReady;
      $("s1-firmware-check").disabled = !uploadReady || !$("s1-firmware-file").files.length;
    }
    $("s1-firmware-file").accept = (sl1Buildroot || miniS1Speaker) ? ".tar.gz,.tgz" : status.upgrade?.signedUpload ? ".tar,.tar.gz,.tgz" : ".tar";
    setText("s1-firmware-current", status.upgrade?.installedVersion || DASH);
    const installNote = status.upgrade?.installReady ? (miniS1Speaker ? "miniCanInstall" : "canInstall") : miniS1Speaker ?
      (status.upgrade?.signedUpload ? "miniVerifyOnly" : "miniMissingKey") : "install";
    setText("s1-firmware-install-note", [t("s1.firmware." + installNote), status.upgrade?.reason].filter(Boolean).join(" "));
  } catch {
    setText("s1-firmware-error", t("s1.firmware.unavailable"));
  } finally {
    button.disabled = false;
  }
}
const initialConfig = renderConfig;
renderConfig = function (services, settings) {
  initialConfig(services, settings);
  const wifiSwitch = document.querySelector('[data-switch="wifi"] .sw');
  if (wifiSwitch) wifiSwitch.disabled = !lastNet?.wifi.usb;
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
      if (sharedVoice && id === "view-ring") {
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
    sw.disabled = !w.usb || !w.controllable;
    sw.setAttribute("aria-checked", String(w.powered));
  }
  $("wifi-forget").disabled = !(w.usb || onSetupAP) || !w.configured;
  $("wifi-other").disabled = !(w.usb || onSetupAP) || !w.powered;
  $("wifi-scan").disabled = !w.powered;
};
const boardStrings = {
  "wf.lead": "The wireless network used by the SL1.",
  "wf.note":
    "Choose a WPA2-Personal network over USB or the speaker hotspot. The speaker saves it after connecting.",
  "wf.forgotten": "Network forgotten.",
  "wf.airplay": "AirPlay receiver",
  "wf.airplayNote": "",
  "sl1.accept": "Confirm pairing",
  "sl1.decline": "Decline",
  "sl1.enter": "Enter the code shown on your phone",
  "sl1.compare": "Confirm on both devices",
  "sl1.pending": "Not available on SL1",
  "sl1.muteMic": "Mute microphones",
  "sl1.unmuteMic": "Unmute microphones",
  "login.note": "Enter the PIN or password configured for this speaker.",
  "sl1.backup": "Back up or restore SL1 settings",
  "sl1.mics": "Six-microphone array and mute",
  "sl1.led": "Set the idle LED colour",
  "bt.note":
    "Select this speaker on your phone and confirm the pairing request here.",
  "bt.lead": "Phones play music on the SL1 over Bluetooth.",
  "lr.red": "The SL1 has one RGB status LED.",
};
Object.assign(STRINGS.en, boardStrings);
Object.assign(STRINGS.de, {
  "bt.note": "Den SL1 am Telefon auswählen und die Kopplung hier bestätigen.",
  "bt.lead": "Musik vom Telefon über den SL1 abspielen.",
  "lr.red": "Der SL1 hat eine RGB-Status-LED.",
});
STRINGS.zh = {
  "wf.lead": "SL1 当前使用的无线网络。",
  "wf.note":
    "通过 USB 或音箱热点选择家庭 Wi-Fi。连接成功后音箱会保存网络。",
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
  "sl1.accept": "确认配对",
  "sl1.decline": "拒绝",
  "sl1.enter": "输入手机显示的配对码",
  "sl1.compare": "请在两端核对并确认",
  "sl1.pending": "SL1 待适配",
  "sl1.muteMic": "麦克风静音",
  "sl1.unmuteMic": "解除麦克风静音",
  "login.note": "本次启动的网页凭据可通过 SL1 的 USB 串口查看。",
  "sl1.backup": "备份或恢复 SL1 设置",
  "sl1.mics": "六麦阵列与麦克风静音",
  "sl1.led": "设置待机灯色",
  "bt.note": "在手机上选择上方的蓝牙名称，并在这里确认配对请求。",
  "bt.lead": "用手机连接 SL1，即可通过蓝牙播放音乐。",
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
  "lr.red": "SL1 有一颗 RGB 状态灯。",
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
  localStorage.getItem("sl1-language") ||
  navigator.language;
if (/^zh/i.test(boardLanguage)) lang = "zh";
for (const [selector, key, en, zh] of [
  [
    '#nav [data-view="bluetooth"], #view-bluetooth h2',
    "sl1.bluetooth",
    "Bluetooth",
    "蓝牙",
  ],
  ["#view-bluetooth .kv dt:first-child", "sl1.bluetooth", "Bluetooth", "蓝牙"],
  ["#view-bluetooth .kv dt:nth-of-type(2)", "sl1.name", "Name", "名称"],
  [
    '#nav [data-view="system"], #view-system h2',
    "sl1.system",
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
$("data-restore-need").hidden = true;
for (const id of [
  ...(!sharedVoice ? ["reboot"] : []),
  "upd-check",
  "vc-model-get",
  "vc-key-test",
  "vc-key-save",
  "vc-say-text",
  "fireos-pick",
  "wz-model-get",
  "wz-key-test",
  "wz-key",
  "wz-place-q",
  "wz-data-init",
]) {
  const c = $(id);
  if (c) {
    c.disabled = true;
    c.inert = true;
    c.title = unsupported();
  }
}
const formSubmit = $("vc-say").querySelector('button[type="submit"]');
formSubmit.disabled = formSubmit.inert = true;
for (const card of $("view-home").querySelectorAll(".card:not([hidden])"))
  unavailableCard(card);
// The Echo shares this setting between AirPlay and Bluetooth. On SL1 only
// the Bluetooth card can rename the Bluetooth adapter.
document.querySelector('#view-wifi [data-rows="name:device"]').dataset.rows =
  "airplay.name";
document.querySelector("#wifi-signal").previousElementSibling.dataset.i18n =
  "sl1.signal";
STRINGS.en["sl1.signal"] = "Signal";
STRINGS.zh["sl1.signal"] = "信号强度";
const boardStyle = el("style");
boardStyle.textContent = `
#t-mic[aria-disabled="false"] { cursor: pointer; }
#s1-ssh-keys { width:100%; resize:vertical; color:inherit; background:var(--field);
  border:1px solid var(--field-line); border-radius:10px; padding:8px 10px; font:inherit; }
#view-wifi .cols { grid-template-columns:minmax(0,1fr); }
#view-wifi .cols > .col { display:contents; }
#view-wifi .card.first { order:-2; }
#view-wifi .card:has([data-switch="wifi"]) { order:-1; }
#beams .bt-bg[data-s1-voice-lit] { stroke: var(--voice); stroke-opacity: .7; }
.s1-mic-positions { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:6px; margin:8px 0; }
.s1-mic-positions button { text-align:left; }
.s1-mic-positions button[aria-pressed="true"] { border-color:var(--accent); background:var(--accent-soft); }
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
const s1RingDefaults = {"visualizer.style":"level", "ring.brightness":"100", "ring.standby":"on", "volume.ring":"on"};
if (sharedVoice) {
  SETUP_STEPS.splice(0, SETUP_STEPS.length, "welcome", "auth", "wifi", "name", "done");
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
  const upstreamOpenSetup = openSetup;
  openSetup = async function() {
    await upstreamOpenSetup();
    const names = DEVICE_NAMES.filter(name => name in conf).map(name => conf[name]);
    if (new Set(names).size > 1) setText("wz-name-both", names.join(" · "));
  };
  renderSummary = function() {
    const connected = wifi?.state === "connected";
    $("wz-summary").replaceChildren(
      statusRow(t("sec.login"), authOn() ? t("scope." + auth.auth) : t("wz.sumLoginNone"),
        t(authOn() ? "wz.protected" : "wz.open"), authOn() ? "on" : ""),
      statusRow(t("nav.wifi"), (connected ? wifi.ssid : wifi?.configured) || t("wz.sumWifiNone"),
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
    ["wz.authNote", "Connect through USB to change login settings.", "通过 USB 管理页修改登录设置。", "Anmeldeeinstellungen über USB ändern."],
    ["wz.nameText", "The name appears in Bluetooth, DLNA and AirPlay device lists.", "此名称会显示在蓝牙、DLNA 和 AirPlay 的设备列表中。", "Der Name erscheint in den Gerätelisten von Bluetooth, DLNA und AirPlay."],
    ["wz.nameNote", "Use up to 48 bytes and omit the percent sign.", "名称最多 48 字节，请避开百分号。", "Bis zu 48 Byte ohne Prozentzeichen."],
    ["wz.wifiNote", "Saved Wi-Fi settings are used at each startup.", "音箱开机会连接已保存的 Wi‑Fi。", "Gespeicherte WLAN-Einstellungen werden beim Start verwendet."],
  ]) {
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
    STRINGS.de[key] = de;
  }
  $("wz-name").placeholder = document.title.replace("CMCC-", "") + "-Souds-XXXX";

}
if (sharedVoice || miniS1Speaker) {
  const security = $("view-security");
  $("auth-box").hidden = true;
  const webCard = security.querySelector('[data-switch="webui"]').closest(".card");
  const sshCard = security.querySelector('[data-switch="telnet"]').closest(".card");
  webCard.removeAttribute("data-optional");
  sshCard.removeAttribute("data-optional");
  webCard.innerHTML = `
    <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-window"/></svg>
      <span data-i18n="feature.webui"></span></h3></div>
    <form id="s1-web-access" class="bar">
      <label for="s1-web-scope" data-i18n="s1.security.access"></label>
      <select id="s1-web-scope" disabled>
        <option value="any" data-i18n="s1.security.lan"></option>
        <option value="usb" data-i18n="s1.security.usb"></option>
      </select>
      <button class="pri" data-i18n="com.save" disabled></button>
    </form>
    <p class="muted" data-i18n="s1.security.http"></p>
    <p class="muted" id="s1-web-message" role="status"></p>`;
  sshCard.innerHTML = `
    <div class="ch"><h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-debug"/></svg>
      <span>Dropbear SSH</span></h3><span id="s1-ssh-state" class="pill">–</span></div>
    <p class="muted" data-i18n="s1.security.sshNote"></p>
    <form id="s1-ssh-access">
      <div class="bar">
        <label for="s1-ssh-mode" data-i18n="s1.security.access"></label>
        <select id="s1-ssh-mode" disabled>
          <option value="off" data-i18n="com.off"></option>
          <option value="usb" data-i18n="s1.security.usb"></option>
          <option value="any" data-i18n="s1.security.lan"></option>
        </select>
      </div>
      <div class="stack" id="s1-ssh-key-form" hidden>
        <label for="s1-ssh-keys" data-i18n="s1.security.keys"></label>
        <textarea id="s1-ssh-keys" rows="3" maxlength="14000" disabled autocomplete="off" autocapitalize="off" spellcheck="false"></textarea>
        <div class="bar"><button class="pri" data-i18n="com.save" disabled></button></div>
      </div>
    </form>
    <p id="s1-ssh-message" class="muted" role="status"></p>`;

  for (const [name, en, zh] of [
    ["access", "Access from", "访问范围"],
    ["lan", "USB and Wi-Fi", "USB 和 Wi‑Fi"],
    ["usb", "USB only", "仅 USB"],
    ["http", "Web management uses HTTP.", "网页管理使用 HTTP。"],
    ["sshNote", "Root access on port 22 with an SSH public key.", "通过 SSH 公钥登录 root，端口为 22。"],
    ["keys", "OpenSSH public keys, one per line", "OpenSSH 公钥，每行一条"],
    ["usbEdit", "Open the USB management page to change these settings.", "请从 USB 管理页修改安全设置。"],
    ["storage", "Persistent storage is required to save security settings.", "保存安全设置需要可用的持久存储。"],
    ["unavailable", "Could not read security settings.", "无法读取安全设置。"],
    ["sshUnavailable", "Dropbear is unavailable.", "Dropbear 尚不可用。"],
    ["notRunning", "Stopped", "未运行"],
  ]) {
    STRINGS.en["s1.security." + name] = en;
    STRINGS.zh["s1.security." + name] = zh;
  }
  Object.assign(STRINGS.zh, {
    "sec.lead": "管理网页登录、访问范围和 SSH。",
    "sec.login": "网页登录",
    "sec.loginNote": "可以用 PIN 或密码保护管理页。",
    "sec.usbOnly": "请从 USB 管理页修改登录设置。",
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

  const webForm = $("s1-web-access"), sshForm = $("s1-ssh-access");
  const webScope = $("s1-web-scope"), sshMode = $("s1-ssh-mode"), sshKeys = $("s1-ssh-keys");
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
    $("s1-ssh-key-form").hidden = !state.editable || !state.sshAvailable;
    const editMessage = state.editable ? "" : t("s1.security." + (state.usb ? "storage" : "usbEdit"));
    setText("s1-web-message", editMessage);
    setText("s1-ssh-message", state.sshAvailable ? editMessage : t("s1.security.sshUnavailable"));
    setPill("s1-ssh-state", t(state.sshRunning ? "com.on" : state.ssh === "off" ? "com.off" : "s1.security.notRunning"),
      state.sshRunning ? "on" : "");
    renderSecurityEdits();
    renderOpen();
  };
  let securityReading = false;
  async function refreshS1Security() {
    if (securityBusy || securityReading) return;
    securityReading = true;
    try {
      updateSecurity(await boardRequest("security"));
    } catch (err) {
      setText("s1-web-message", err.message || t("s1.security.unavailable"));
    } finally {
      securityReading = false;
    }
  }
  for (const [form, message, data] of [
    [webForm, "s1-web-message", () => ({web: webScope.value})],
    [sshForm, "s1-ssh-message", () => ({mode: sshMode.value, keys: sshKeys.value})],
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
        setText(message, err.message || t("s1.security.unavailable"));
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
    $("auth-msg").hidden = !!auth?.manageLogin;
    await refreshS1Security();
  };
}
if (sharedFirmware) {
  const updateCard = $("upd-card");
  for (const content of updateCard.children) content.hidden = true;
  const firmware = el("div");
  firmware.innerHTML = `
    <div class="ch">
      <h3 class="ct"><svg class="i ico" aria-hidden="true"><use href="#i-up"/></svg><span data-i18n="s1.firmware.title"></span></h3>
      <button id="s1-firmware-refresh" type="button" class="ghost" data-i18n="com.refresh"></button>
    </div>
    <dl class="kv">
      <dt data-i18n="s1.firmware.kernel"></dt><dd id="s1-firmware-kernel">–</dd>
      <dt data-i18n="s1.firmware.bootSource"></dt><dd id="s1-firmware-boot">–</dd>
      <dt data-i18n="s1.firmware.settings"></dt><dd id="s1-firmware-settings">–</dd>
      <dt data-i18n="s1.firmware.installed"></dt><dd id="s1-firmware-current">–</dd>
      <dt><code>${sl1Buildroot ? "BOOTIMG1 / BOOTIMG2" : miniS1Speaker ? "kernel" : "boot"}</code></dt><dd id="s1-firmware-boot-size">–</dd>
      <dt><code>${sl1Buildroot ? "ROOTFS1 / ROOTFS2" : "system"}</code></dt><dd id="s1-firmware-system-size">–</dd>
      <dt><code>${sl1Buildroot ? "USRDATA" : miniS1Speaker ? "userdata" : "data"}</code></dt><dd id="s1-firmware-data-size">–</dd>
    </dl>
    <form id="s1-firmware-check-form" class="bar">
      <label for="s1-firmware-file" data-i18n="s1.firmware.file"></label>
      <input type="file" id="s1-firmware-file" accept=".tar" required>
      <button id="s1-firmware-check" type="submit" class="pri" data-i18n="s1.firmware.check" disabled></button>
    </form>
    <progress id="s1-firmware-progress" max="100" value="0" hidden></progress>
    <p class="muted" id="s1-firmware-result" role="status"></p>
    <button id="s1-firmware-install" class="pri" type="button" data-i18n="s1.firmware.confirm" hidden></button>
    <p id="s1-firmware-install-note" class="note"></p>
    <p class="muted" id="s1-firmware-error" role="status"></p>
  `;
  updateCard.append(firmware);
  $("s1-firmware-refresh").onclick = refreshS1Firmware;
  const firmwareFile = $("s1-firmware-file");
  const firmwareCheck = $("s1-firmware-check");
  const firmwareProgress = $("s1-firmware-progress");
  const firmwareInstall = $("s1-firmware-install");
  let stagedFirmware;
  firmwareInstall.onclick = async () => {
    if (!stagedFirmware) return;
    const confirmKey = stagedFirmware.usbRecovery ? "miniUSBConfirm" : "confirmText";
    if (!window.confirm(t("s1.firmware." + confirmKey, [stagedFirmware.package.version]))) return;
    firmwareUploadBusy = true;
    firmwareInstall.disabled = firmwareFile.disabled = firmwareCheck.disabled = true;
    try {
      if (sl1Buildroot) {
        const response = await fetch("/api/firmware-install?id=" + encodeURIComponent(stagedFirmware.id), {
          method: "POST", headers: {"Content-Type": "application/octet-stream", "X-SL1-Request": "1"},
          body: firmwareFile.files[0],
        });
        if (!response.ok) throw new Error((await response.json()).error || response.statusText);
      } else {
        await boardRequest("firmware-install", {id: stagedFirmware.id}, 150000);
      }
      setText("s1-firmware-result", t(stagedFirmware.usbRecovery ? "s1.firmware.miniUSBRebooting" : "s1.firmware.rebooting"));
    } catch (err) {
      firmwareUploadBusy = false;
      firmwareInstall.disabled = firmwareFile.disabled = firmwareCheck.disabled = false;
      if (sl1Buildroot) {
        firmwareInstall.hidden = true;
        stagedFirmware = undefined;
      }
      setText("s1-firmware-result", err.message || t("s1.firmware.uploadFailed"));
    }
  };
  firmwareFile.onchange = () => {
    stagedFirmware = undefined;
    firmwareInstall.hidden = true;
    firmwareCheck.disabled = !firmwareFile.files.length;
    setText("s1-firmware-result", "");
  };
  $("s1-firmware-check-form").onsubmit = (event) => {
    event.preventDefault();
    const file = firmwareFile.files[0];
    if (!file || firmwareCheck.disabled) return;
    firmwareUploadBusy = true;
    firmwareFile.disabled = firmwareCheck.disabled = true;
    firmwareInstall.hidden = true;
    stagedFirmware = undefined;
    firmwareProgress.hidden = false;
    firmwareProgress.value = 0;
    setText("s1-firmware-result", t("s1.firmware.uploading"));
    const xhr = new XMLHttpRequest();
    const signed = miniS1Speaker || /\.(tar\.gz|tgz)$/i.test(file.name);
    xhr.open("POST", signed ? "/api/firmware-stage" : "/api/firmware-check");
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.setRequestHeader("X-SL1-Request", "1");
    xhr.upload.onprogress = (progress) => {
      if (progress.lengthComputable) firmwareProgress.value = 100 * progress.loaded / progress.total;
    };
    xhr.upload.onload = () => setText("s1-firmware-result", t("s1.firmware.checking"));
    xhr.onerror = () => setText("s1-firmware-result", t("s1.firmware.uploadFailed"));
    xhr.responseType = "json";
    xhr.onload = () => {
      const result = xhr.response;
      if (xhr.status === 200 && result?.package?.model) {
        stagedFirmware = result;
        firmwareInstall.hidden = !result.installReady;
        const manifest = result.package;
        let message = "s1.firmware.staged";
        if (result.usbRecovery) message = "s1.firmware.miniUSBVerified";
        else if (miniS1Speaker && !result.installReady) message = "s1.firmware.miniVerified";
        setText("s1-firmware-result", t(message, [manifest.version, manifest.kernel]));
      } else if (xhr.status === 200 && result?.model) {
        setText("s1-firmware-result", t("s1.firmware.checked", [result.model, result.version, fmtBytes(result.systemBytes)]));
      } else {
        setText("s1-firmware-result", result?.error || t("s1.firmware.uploadFailed"));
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
    ["checked", "{0} {1} · {2} · integrity check passed. Installation requires the recovery environment.", "{0} {1} · {2} · 完整性校验通过。安装需接入恢复环境。"],
    ["miniVerified", "{0} · Linux {1} · signature and image checks passed.", "{0} · Linux {1} · 签名和镜像校验通过。"],
    ["miniCanInstall", "Upload and verify the signed MINI-S1 package. Large packages use the Micro-USB recovery page.", "上传并校验 MINI-S1 签名包。大包通过 Micro‑USB 恢复页面安装。"],
    ["miniUSBVerified", "{0} · Linux {1} · verified. Installation continues in the USB recovery page.", "{0} · Linux {1} · 校验通过。确认后到 USB 恢复页面安装。"],
    ["miniUSBConfirm", "Restart to install {0}? Connect your computer with Micro-USB. After restart, open http://192.168.78.1/ and upload this same file.", "重启并安装 {0}？请用 Micro‑USB 连接电脑，重启后打开 http://192.168.78.1/ 并上传同一个固件文件。"],
    ["miniUSBRebooting", "Restarting into USB recovery. Open http://192.168.78.1/ after the USB network reconnects.", "正在进入 USB 恢复环境。USB 网络接通后打开 http://192.168.78.1/。"],
    ["miniVerifyOnly", "Package verification is available. Installation requires MINI-S1 recovery.", "可以校验升级包，安装需要 MINI-S1 恢复环境。"],
    ["miniMissingKey", "Package verification requires the MINI-S1 upgrade public key.", "校验升级包需要 MINI-S1 升级公钥。"],
    ["install", "Install the CMCC-S1 update image over Micro-USB with Amlogic USB Burning Tool.", "目前通过 Micro‑USB 和 Amlogic USB Burning Tool 安装 CMCC-S1 升级镜像。"],
    ["canInstall", "Upload the signed CMCC-S1 archive and confirm to install in recovery.", "上传 CMCC-S1 签名包，确认后进入恢复环境安装。"],
    ["installed", "Last installed release", "最近安装版本"],
    ["confirm", "Install and reboot", "确认安装并重启"],
    ["confirmText", "Install CMCC-S1 firmware {0}? The device will reboot.", "安装 CMCC-S1 固件 {0}？设备将重启。"],
    ["staged", "{0} · Linux {1} · signature and images verified, package saved.", "{0} · Linux {1} · 签名与镜像校验通过，升级包已保存。"],
    ["rebooting", "Rebooting into recovery. Reopen this page after the installation.", "正在重启进入恢复环境。安装完成后可重新打开本页。"],
    ["uploadFailed", "Firmware upload failed.", "固件上传失败。"],
    ["unavailable", "Firmware status could not be read.", "读取固件状态失败。"],
  ]) {
    STRINGS.en["s1.firmware." + key] = en;
    STRINGS.zh["s1.firmware." + key] = zh;
  }
  if (sl1Buildroot) {
    const messages = {
      install: ["Requires SL1 A/B U-Boot, a writable inactive slot and the release key.", "需要 SL1 双槽引导、可写的备用槽和升级公钥。"],
      canInstall: ["Verify a signed SL1 package, then confirm to replace the inactive slot.", "选择签名的 SL1 升级包，校验后确认覆盖备用槽。"],
      staged: ["{0} · Linux {1} · Package verified.", "{0} · Linux {1} · 升级包已校验。"],
      confirmText: ["Replace the inactive slot with SL1 {0} and restart? On the first B-to-A upgrade this replaces the factory A system.", "将备用槽覆盖为 SL1 {0} 并重启？首次从 B 升 A 会覆盖 A 槽的原厂系统。"],
      rebooting: ["Restarting to try the updated slot.", "正在重启并试用新槽。"],
    };
    for (const [key, [en, zh]] of Object.entries(messages)) {
      STRINGS.en["s1.firmware." + key] = en;
      STRINGS.zh["s1.firmware." + key] = zh;
    }
  }
}
if (sharedRing) {
  const usb = location.hostname === (sl1Buildroot ? "192.168.77.1" : "192.168.78.1");
  for (const [key, en, zh, de] of [
    ["title", "Wi-Fi setup mode", "配网模式", "WLAN-Einrichtung"],
    ["off", "Off", "已关闭", "Aus"],
    ["usb", "USB control only", "仅可通过 USB 管理", "Steuerung nur per USB"],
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
    toggle.disabled = !usb || !isAdmin() || s.setupBLE === undefined;
    const status = modes.join(" · ") || t("setup.off");
    setText("setup-mode-state", usb ? status : status + " · " + t("setup.usb"));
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
      await boardRequest("wifi-provision", { value: Number(enable) }, 55000);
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
        <div class="ch"><h3 class="ct">Home Assistant · ESPHome</h3><span class="hsw"><span class="pill" id="s1-esphome-state">–</span><button class="sw" id="s1-esphome-switch" type="button" role="switch" aria-label="ESPHome" aria-checked="false" disabled></button></span></div>
        <p class="muted" data-i18n="s1.esphomeSetup"></p>
        <dl class="kv">
          <dt data-i18n="s1.integrationAddress"></dt><dd><code id="s1-esphome-address">–</code></dd>
          <dt data-i18n="s1.integrationPort"></dt><dd><code>6053</code></dd>
        </dl>
        <div class="bar"><a class="btn" href="#voice" data-i18n="s1.voiceSettings"></a></div>
      </div>
    </div>
    <div class="col">
      <div class="card">
        <div class="ch"><h3 class="ct">Music Assistant · Sendspin</h3><span class="hsw"><span class="pill" id="s1-sendspin-state">–</span><button class="sw" id="s1-sendspin-switch" type="button" role="switch" aria-label="Sendspin" aria-checked="false" disabled></button></span></div>
        <p class="muted" data-i18n="s1.sendspinSetup"></p>
        <dl class="kv">
          <dt data-i18n="s1.integrationAddress"></dt><dd><code id="s1-sendspin-address">–</code></dd>
          <dt data-i18n="s1.integrationPort"></dt><dd><code>8928</code></dd>
        </dl>
      </div>
    </div>
    <div class="bar wide" id="s1-integration-needs-wifi" hidden>
      <a class="btn" href="#wifi" data-i18n="s1.integrationWifi"></a>
    </div>
  `;
  previousHomeCards.after(integrations);
  for (const [key, en, zh] of [
    ["sh.lead", "Connect this speaker to Home Assistant and Music Assistant on your local network.", "将音箱接入同一局域网内的 Home Assistant 和 Music Assistant。"],
    ["s1.esphomeSetup", "Add CMCC-S1 in Home Assistant under Settings → Devices & services → ESPHome, then assign an Assist pipeline. If discovery is unavailable, enter the address and port below.", "在 Home Assistant 的「设置 → 设备与服务 → ESPHome」添加 CMCC-S1，然后分配 Assist 语音流水线。如果没有自动发现，可手动填写下面的地址和端口。"],
    ["s1.sendspinSetup", "Enable the Sendspin player provider in Music Assistant and select the discovered CMCC-S1 player.", "在 Music Assistant 中启用 Sendspin 播放器提供方，然后选择发现的 CMCC-S1 播放器。"],
    ["s1.integrationAddress", "Wi-Fi address", "Wi-Fi 地址"],
    ["s1.integrationPort", "TCP port", "TCP 端口"],
    ["s1.voiceSettings", "Voice settings", "语音设置"],
    ["s1.integrationWifi", "Connect to Wi-Fi", "连接 Wi-Fi"],
    ["s1.integrationListening", "Listening on device", "设备端监听中"],
    ["s1.integrationOffline", "Service offline", "服务未运行"],
    ["s1.integrationDisabled", "Off", "已关闭"],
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
        const button = $("s1-" + service + "-switch");
        button.setAttribute("aria-checked", String(enabled));
        button.disabled = !isAdmin();
        setText("s1-" + service + "-address", status.address || DASH);
        const label = status[service] ? "s1.integrationListening" : enabled ? "s1.integrationOffline" : "s1.integrationDisabled";
        setPill("s1-" + service + "-state", t(label), status[service] ? "on" : enabled ? "warn" : "");
      }
      $("s1-integration-needs-wifi").hidden = !!status.address;
    } catch {
      // Connectivity is reported by the shared status banner.
    }
  }
  for (const service of integrationNames) {
    const button = $("s1-" + service + "-switch");
    button.onclick = async () => {
      const value = button.getAttribute("aria-checked") === "true" ? 0 : 1;
      integrationWrites++;
      button.disabled = true;
      try {
        await boardRequest("set-integration", {id:service, value});
        button.setAttribute("aria-checked", String(!!value));
        setPill("s1-" + service + "-state", t(value ? "s1.integrationListening" : "s1.integrationDisabled"), value ? "on" : "");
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
  soundHeading.dataset.i18n = "s1.sounds";
  soundCard.append(soundHeading, soundRows);
  $("view-sound").querySelector(".col .card.first").after(soundCard);
  STRINGS.en["s1.sounds"] = "Chimes";
  STRINGS.zh["s1.sounds"] = "提示音";
  STRINGS.de["s1.sounds"] = "Signaltöne";
  const soundSwitches = [
    ["operation", "operation_sounds", "Operation sounds", "操作提示音", "Bedientöne"],
    ["startup", "startup_chime", "Startup chime", "开机提示音", "Startton"],
    ["wake", "wake_chime", "Wake chime", "唤醒提示音", "Aktivierungston"],
  ].map(([setting, id, en, zh, de]) => {
    const key = "s1.sounds." + setting;
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
    STRINGS.de[key] = de;
    const row = el("li"), label = el("span"), toggle = el("button", "sw");
    label.id = "s1-sound-" + setting;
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
  let sounds, soundRevision = 0, savingSound = false;
  function renderSounds() {
    for (const {setting, toggle} of soundSwitches) {
      toggle.setAttribute("aria-checked", String(!!sounds?.[setting]));
      toggle.disabled = savingSound || !sounds || !isAdmin();
    }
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
    "dbg.hw": "硬件", "dbg.previous": "上次启动（pstore）", "dbg.current": "本次启动",
    "dbg.noPrevious": "暂无上次启动日志。断电后内存中的日志会丢失。",
    "s1.limit": "当前调频上限",
  });
  STRINGS.en["s1.limit"] = "Frequency limit";
  STRINGS.de["s1.limit"] = "Taktgrenze";
  $("cpu-max").previousElementSibling.dataset.i18n = "s1.limit";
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
    s1RingDefaults[key] = "100";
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
    "sl1.led": "待机灯色",
  });
  Object.assign(STRINGS.en, {
    "lr.lead": "View the ring and set its standby colour.",
    "lr.red": "The red, green and blue channels set the colour of the whole ring.",
    "feature.bootanim": "Startup blink",
    "feature.bootanim:help": "The ring blinks three times at startup.",
    "sl1.led": "Standby colour",
  });
}
if (sl1Buildroot) {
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
    "sl1.led":"待机灯色（RGB 驱动值）",
  });
  Object.assign(STRINGS.en, {
    "nav.ring":"Status light", "lr.lead":"View the lower status light and set its idle colour.",
    "lr.red":"Volume changes light the LED orange. Higher levels are brighter. Red means the microphones are muted.",
    "lr.ring":"Status light", "feature.ring":"Status light", "feature.ring:help":"Control the lower RGB indicator.",
    "feature.bootanim":"Startup blink", "feature.bootanim:help":"The blue indicator blinks three times at startup.",
    "lr.vizNote":"The indicator follows the sound playing through the speaker.",
    "visualizer.style:help":"Level follows the playback loudness. Spectrum colours the LED by the strongest frequency band.",
    "volume.ring:help":"Show the master volume in orange for two seconds.",
    "sl1.led":"Idle colour (RGB drive levels)",
  });
  Object.assign(STRINGS.de, {
    "nav.ring":"Statuslicht", "lr.lead":"Das untere Statuslicht anzeigen und seine Ruhefarbe einstellen.",
    "lr.ring":"Statuslicht", "feature.ring":"Statuslicht", "feature.bootanim":"Startblinken",
    "feature.bootanim:help":"Die blaue LED blinkt beim Start dreimal.",
    "lr.vizNote":"Die LED reagiert auf die Audiowiedergabe.",
    "visualizer.style:help":"Pegel steuert die Helligkeit. Spektrum zeigt das stärkste Frequenzband als Farbe.",
    "volume.ring:help":"Die LED zeigt die Lautstärke zwei Sekunden lang orange an.",
    "lr.red":"Lautstärkeänderungen lassen die LED orange leuchten. Höhere Stufen leuchten heller. Rot zeigt stummgeschaltete Mikrofone an.",
    "sl1.led":"Ruhefarbe (RGB-Steuerwerte)",
  });
}
if (sharedRing) {
  every(120, () => (view === "ring" || sl1Buildroot && view === "overview") && !document.hidden && isAdmin(), async () => {
    try {
      const frame = await boardRequest("ring-frame", undefined, 2000);
      if (sl1Buildroot || miniS1Speaker) {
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
    ["s1.echo", "Echo cancellation", "回声消除"],
    ["s1.calibration", "Acoustic calibration", "声学校准"],
    ["s1.waiting", "Waiting for wake word", "等待唤醒"],
    ["s1.muted", "Microphone muted", "麦克风已静音"],
    ["s1.offline", "Assistant offline", "语音服务离线"],
    ["s1.error", "Assist error", "Assist 出错"],
    ["s1.noReference", "Playback reference unavailable", "缺少扬声器回采参考"],
    ["s1.echoStandby", "Waiting for playback reference", "等待播放回采"],
    ["s1.echoError", "Audio processing error", "音频处理异常"],
    ["s1.noDirection", "Awaiting a clear sound source", "等待明确声源"],
    ["s1.orientation", "Align microphone positions", "校准麦克风方位"],
    ["s1.orientHelp", "Hold your mouth close to the selected hole, click Measure, and speak for two seconds.", "先将嘴靠近所选拾音孔，点「测量」后说一个短句，保持两秒。"],
    ["s1.mapped", "Saved", "已保存"],
    ["s1.tryCloser", "Try again with your mouth 2–3 cm from the selected hole.", "请把嘴移到离所选拾音孔约 2–3 厘米，再测一次。"],
    ["s1.usedMic", "This channel is saved for another hole. Check the selected position.", "这一路已保存到另一个拾音孔，请核对所选方位。"],
    ["s1.measure", "Measure", "测量"],
    ["s1.front", "Top · mute", "上方 · 静音键"],
    ["s1.right", "Right · volume up", "右侧 · 音量＋"],
    ["s1.bottom", "Bottom · play/pause", "下方 · 播放／暂停键"],
    ["s1.left", "Left · volume down", "左侧 · 音量－"],
    ["s1.calibrate", "Measure room acoustics", "测量房间声学"],
    ["s1.measuring", "Measuring…", "测量中…"],
    ["s1.uncalibrated", "Pending calibration", "待校准"],
    ["s1.enabled", "On", "已启用"],
    ["s1.hint", "Top view. Microphone mute at the top, volume down left, volume up right, play/pause below, phone in the center.", "俯视图。上方静音、左减右加、下方播放／暂停，中央为电话键。"],
    ["s1.nearPlay", "Play/Pause", "播放／暂停"],
    ["s1.micChannel", "Microphone {0}", "麦克风通道 {0}"],
    ["s1.measureTimeout", "Connection interrupted during measurement. Reconnect and check the saved position.", "测量期间连接中断。请在重连后确认该方位是否已保存。"],
  ]) {
    STRINGS.en[key] = en;
    STRINGS.zh[key] = zh;
  }
  if (sl1Buildroot) {
    for (const [angle, key, en, zh, de] of [
      [0, "front", "Front", "正前方", "Vorne"], [90, "right", "Right", "右侧", "Rechts"],
      [180, "back", "Back", "后方", "Hinten"], [270, "left", "Left", "左侧", "Links"],
    ]) {
      const label = "sl1.near." + key;
      STRINGS.en[label] = en;
      STRINGS.zh[label] = zh;
      STRINGS.de[label] = de;
      BEAM_BUTTONS[angle / 90] = [angle, label];
    }
    Object.assign(STRINGS.zh, {"s1.front":"上方静音键 · 0°", "s1.right":"右侧音量＋ · 90°", "s1.orientHelp":"从静音键一侧约半米处说两秒，再从音量＋一侧重复。", "s1.hint":"俯视图以静音键为 0°，音量＋为 90°。下方短条是状态灯。"});
    Object.assign(STRINGS.en, {"s1.front":"Mute · 0°", "s1.right":"Volume up · 90°", "s1.orientHelp":"Measure two seconds of speech from half a metre away, first by the mute key, then by volume up.", "s1.hint":"Top view. Mute is 0°, volume up is 90°. The lower bar is the status light."});
  }
  if (sl1Buildroot) {
    for (const [key, en, zh] of [
      ["bottom", "Play · 180°", "下方播放键 · 180°"], ["left", "Volume down · 270°", "左侧音量－ · 270°"],
      ["upperRight", "Upper right · 30°", "右上拾音孔 · 30°"], ["lowerRight", "Lower right · 150°", "右下拾音孔 · 150°"],
      ["lowerLeft", "Lower left · 210°", "左下拾音孔 · 210°"], ["upperLeft", "Upper left · 330°", "左上拾音孔 · 330°"],
    ]) {
      STRINGS.en["s1." + key] = en;
      STRINGS.zh["s1." + key] = zh;
    }
    STRINGS.zh["s1.orientHelp"] = "站在所选方位，距音箱约半米，点「测量」并说话两秒。可先测静音键和音量＋两侧，再按需补测其他方位。";
    STRINGS.en["s1.orientHelp"] = "Speak for two seconds from the selected direction, half a metre away. Start at mute and volume up, then measure other directions as needed.";
    STRINGS.zh["sl1.axisUnclear"] = "未取得稳定时差。请从所选方位说话两秒。";
    STRINGS.en["sl1.axisUnclear"] = "No stable arrival times. Speak from the selected direction for two seconds.";
    STRINGS.zh["sl1.axisConflict"] = "测得的方位与已保存的结果不一致，请确认位置后重测。";
    STRINGS.en["sl1.axisConflict"] = "This measurement disagrees with the saved directions. Check the position and measure again.";
  }
  STRINGS.en["vc.hint"] = STRINGS.en["s1.hint"];
  STRINGS.zh["vc.hint"] = STRINGS.zh["s1.hint"];
  if (s1Speaker || miniS1Speaker) BEAM_BUTTONS.splice(0, BEAM_BUTTONS.length,
    [0, "s1.nearPlay"], [90, "vc.near.down"], [180, "vc.near.mic"], [270, "vc.near.up"]);
  $("vc-listen").append(micDetail, microphones);

  const snrValue = $("vc-snr");
  snrValue.hidden = snrValue.previousElementSibling.hidden = true;
  for (const key of ["vc.lgLevel", "vc.lgBeam"])
    $("vc-listen").querySelector('[data-i18n="' + key + '"]').parentElement.hidden = true;
  const micLevels = Array.from({length: sl1Buildroot ? 6 : 4}, () => {
    const label = el("dt"), reading = el("dd", "", DASH);
    snrValue.before(label, reading);
    return {label, reading};
  });

  const controls = el("dl", "kv");
  for (const key of ["echo", "calibration"]) {
    const term = el("dt"), value = el("dd", "", DASH);
    term.dataset.i18n = "s1." + key;
    value.id = "s1-voice-" + key;
    controls.append(term, value);
  }
  document.querySelector('#view-voice [data-rows^="svc:assistant"]').after(controls);
  const calibrate = el("button", "ghost");
  calibrate.type = "button";
  calibrate.dataset.i18n = "s1.calibrate";
  let measuring = false;
  calibrate.onclick = async () => {
    if (measuring) return;
    measuring = calibrate.disabled = measure.disabled = true;
    calibrate.textContent = t("s1.measuring");
    try {
      await boardRequest("voice-calibrate", {}, 16000);
    } catch (error) {
      toast(error.message);
    } finally {
      measuring = false;
      calibrate.textContent = t("s1.calibrate");
      await refreshVoice();
    }
  };
  const orientation = el("details", "more");
  const summary = el("summary");
  summary.dataset.i18n = "s1.orientation";
  const hint = el("p", "note");
  hint.dataset.i18n = "s1.orientHelp";
  const actions = el("div", "bar");
  const positions = el("div", "s1-mic-positions");
  positions.setAttribute("role", "group");
  positions.dataset.i18nAria = "s1.orientation";
  const micSides = sl1Buildroot ? ["front", "right", "bottom", "left", "upperRight", "lowerRight", "lowerLeft", "upperLeft"] : ["front", "right", "bottom", "left"];
  let selectedPosition;
  const positionButtons = micSides.map((side, index) => {
    const button = el("button", "ghost");
    button.type = "button";
    button.dataset.i18n = "s1." + side;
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
  measure.dataset.i18n = "s1.measure";
  measure.disabled = true;
  measure.onclick = async () => {
    if (measuring || selectedPosition == null) return;
    const position = selectedPosition;
    measuring = calibrate.disabled = measure.disabled = true;
    measure.textContent = t("s1.measuring");
    try {
      await boardRequest("voice-orient", {value:position});
      if (selectedPosition === position && position < positionButtons.length-1) selectPosition(position + 1);
    } catch (error) {
      const messages = {
        "orientation signal unclear": "s1.tryCloser",
        "no consistent voice direction": "sl1.axisUnclear",
        "inconsistent microphone directions": "sl1.axisConflict",
        "microphone already mapped to another position": "s1.usedMic",
      };
      const message = error.name === "TimeoutError" || error instanceof TypeError
        ? "s1.measureTimeout" : messages[error.message];
      toast(message ? t(message) : error.message);
    } finally {
      measuring = false;
      measure.textContent = t("s1.measure");
      await refreshVoice();
    }
  };
  actions.append(measure);
  orientation.append(summary, hint, positions, actions);
  const roomActions = el("div", "bar");
  roomActions.append(calibrate);
  controls.after(roomActions, orientation);

  for (const id of ["vc-key", "vc-key-test", "vc-key-save", "vc-place-q", "vc-place-search",
    "vc-place-remove", "vc-say-text"]) {
    $(id).disabled = true;
    $(id).inert = true;
  }

  const upstreamWakeState = wakeState;
  wakeState = function(data) {
    if (!data.board) return upstreamWakeState(data);
    if (miniS1Speaker) {
      paintSL1Indicator(wakeLeds, data.board.ringLights?.[0] || [0, 0, 0]);
      return;
    }
    if (sl1Buildroot) {
      paintSL1Indicator(wakeLeds, data.board.indicatorRGB || [0, 0, 0]);
      return;
    }
    const modes = {listening:"wake", thinking:"think", speaking:"speak"};
    const mode = modes[data.board.phase] || "";
    if (wakeRing.mode !== mode) wakeRing.since = performance.now() / 1000;
    wakeRing.mode = mode;
    const lights = data.board.ringLights;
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

  const upstreamRenderVoice = renderVoice;
  renderVoice = function(data) {
    upstreamRenderVoice(data);
    const status = data.board;
    if (!status) return;
    const phases = {
      idle: ["s1.waiting", "on"], muted: ["s1.muted", "warn"],
      listening: ["vc.listening", "live"], thinking: ["vc.thinking", "live"],
      speaking: ["vc.speaking", "live"], error: ["s1.error", "warn"],
    };
    const [label, cls] = phases[status.phase] || ["s1.offline", ""];
    setPill("vc-state", t(label), cls);
    const wakeLabel = $("vc-wake").previousElementSibling;
    delete wakeLabel.dataset.i18n;
    wakeLabel.textContent = status.wakeWord || DASH;
    setText("vc-hint", t("s1.hint"));
    if (status.direction == null)
      setText("vc-beam", t(status.orientationReady ? "s1.noDirection" : "s1.uncalibrated"));
    for (const [index, tile] of beamTiles.entries()) {
      // Angular sectors start at the bottom. The LED frame starts at the top.
      const rgb = status.ringLights?.[(index + BEAMS / 2) % BEAMS];
      const active = status.direction != null && (miniS1Speaker ? index === Math.floor(status.direction / 30) : rgb?.some(value => value > 0));
      tile.bg.toggleAttribute("data-s1-voice-lit", active);
    }
    const map = status.microphoneMap;
    for (const [channel, {label, reading}] of micLevels.entries()) {
      const side = (s1Speaker || miniS1Speaker) && status.orientationReady ? map.indexOf(channel) : -1;
      label.textContent = side >= 0 ? t("s1." + micSides[side]) : t("s1.micChannel", [channel]);
      const level = status.microphoneDbfs?.[channel];
      reading.textContent = Number.isFinite(level) ? fix(level, 1) + " dBFS" : DASH;
    }
    if (selectedPosition == null && map) {
      selectPosition(Math.max(0, sl1Buildroot ? status.axesSaved.indexOf(false) : map.indexOf(-1)));
    }
    let echoLabel = status.echoCancellation ? "s1.enabled" : "s1.noReference";
    if (s1Speaker) {
      const meter = status.wakeMeter;
      if (status.phase === "muted" || status.phase === "offline") echoLabel = label;
      else if (meter?.processingErrors || (meter?.referenceActive && !meter.echoActive)) echoLabel = "s1.echoError";
      else if (meter && !meter.referenceActive) echoLabel = "s1.echoStandby";
    }
    setText("s1-voice-echo", t(echoLabel));
    const profile = status.profile;
    setText("s1-voice-calibration", profile
      ? profile.delayMs.toFixed(1) + " ms · DRR " + profile.directToReverbDb.toFixed(1) + " dB"
      : t("s1.uncalibrated"));
    for (const [index, button] of positionButtons.entries()) {
      const side = t(button.dataset.i18n);
      const saved = sl1Buildroot ? status.axesSaved?.[index] : map?.[index] >= 0;
      const title = saved ? side + " · " + t("s1.mapped") : side;
      if (button.textContent !== title) button.textContent = title;
    }
    calibrate.disabled = measuring || !isAdmin() || !status.arrayReady || status.phase !== "idle";
    measure.disabled = calibrate.disabled || selectedPosition == null;
    if (miniS1Speaker && !status.echoCancellation) calibrate.disabled = true;
    if (status.phase === "listening") setText("vc-wake", t("ago.now"));
  };
  const upstreamAssistantState = assistantState;
  assistantState = function() {
    if (!voiceNow?.board) return upstreamAssistantState();
    if (miniS1Speaker) return [t("mini.localWake"), voiceNow.board.phase === "offline" ? "warn" : "on"];
    return voiceNow.board.phase === "offline" ? [t("s1.offline"), "warn"] : ["Home Assistant", "on"];
  };
} else {
  const micCard = el("div", "card"), micHeading = el("h3", "ct");
  micHeading.dataset.i18n = "feature.voice";
  micCard.append(micHeading, micDetail, microphones);
  $("vc-listen").before(micCard);
}

if (sl1Buildroot) {
  const upstreamRails = renderRails;
  renderRails = function(rails) {
    upstreamRails(rails.filter(rail => !["nominal", "input"].includes(rail.source)));
    function append(label, value) {
      const row = el("div");
      row.append(el("dt", "", t(label)), el("dd", "", value));
      $("rails").append(row);
    }
    for (const rail of rails.filter(rail => rail.source === "input"))
      append("sl1.inputSupply", fix(rail.mv / 1000, 3) + " V");
  };
}
const macTerm = el("dt");
macTerm.dataset.i18n = "sl1.mac";
const macValue = el("dd");
macValue.id = "wifi-mac";
$("wifi-ipv4").previousElementSibling.before(macTerm, macValue);

const castDefaults = {"airplay.name":"CMCC SL1 AirPlay","dlna.name":"CMCC SL1 DLNA","ntp.server":"ntp.aliyun.com"};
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
for (const id of sharedVoice ? ["factory","custom","pop","dance","blues","classical","jazz","slow","electronic","rock","country","vocal","soft"] : ["factory","custom"]) {
  const button = el("button");
  button.type = "button";
  button.dataset.i18n = "eq." + id;
  button.onclick = () => sharedVoice ? setTuning("profile", undefined, id) : setTuning("profile", Number(id === "custom"));
  eqProfiles.set(id, button);
  profiles.append(button);
}
const eqBank = el("div", "eq-bank");
const eqScale = el("div", "eq-scale");
eqScale.setAttribute("aria-hidden", "true");
const maxBandDb = sharedVoice ? 15 : 20;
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
      scheduleTuning(sharedVoice ? "band" : "gain" + band.slot, Math.round(Number(input.value) * 2), String(band.hz));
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
if (!sharedVoice) addEQFaders(sl1FactoryBands);
const tuningFooter = el("div", "eq-footer");
tuningFooter.append(resetTrims);
tuningCard.append(profiles, eqBank, tuningFooter);
toneCard.remove();

let tuningRevision = 0, tuningWrites = 0, tuningTimer, pendingTuning, lastTuning;
let tuningQueue = Promise.resolve();
function renderSpeakerTuning(panel) {
  lastTuning = panel;
  const available = hasSpeakerTrims(panel);
  if (sharedVoice && available && !faders.length)
    addEQFaders(panel.hz.map(hz => ({hz, db:0})));
  eqBank.hidden = !available;
  const on = available && (sharedVoice ? panel.enabled : !!(panel.eqMode & 1));
  const profile = sharedVoice ? panel?.profile : (panel?.eqMode & 2) ? "custom" : "factory";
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
    input.value = sharedVoice ? panel.halfDB[index] / 2 : band.db + (profile === "custom" ? panel.peq[index] : 0);
    paint();
  }
}
function setTuning(name, value, id) {
  if (pendingTuning) flushTuning();
  tuningWrites++;
  tuningRevision++;
  tuningQueue = tuningQueue.then(async () => {
    try {
      lastTuning = await boardRequest(sharedVoice ? "user-eq" : "speaker-eq", {name, value, id});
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
function resetSpeakerTuning() { return setTuning(sharedVoice ? "reset" : "factory", 0); }
renderSpeakerTuning(null);

// The board reports whether its speaker EQ is available.
const upstreamServicePill = svcPill;
svcPill = function (id, name, enabled, running) {
  if (name !== "dsp") return upstreamServicePill(id, name, enabled, running);
  const eqOn = running && (sharedVoice ? lastTuning?.enabled : !!(lastTuning?.eqMode & 1));
  const label = t(eqOn ? "sl1.eqReady" : running ? "com.off" : "sl1.eqUnavailable");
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
dlnaInfo.dataset.i18n = "sl1.dlnaInfo";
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
timeTitle.dataset.i18n="sl1.networkTime";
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
  ["feature.dsp", s1Speaker ? "CMCC-S1 equalizer" : "Speaker equalizer", s1Speaker ? "CMCC-S1 扬声器均衡器" : "扬声器均衡器"],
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
  ["sl1.inputSupply", "Input voltage", "输入电压"],
  ["snd.dspNote", sharedVoice ? "Adjust ten bands over the factory tuning, from −15 to +15 dB. Choose Factory for 0 dB on every band." : "Band gain: −20 to +20 dB.", sharedVoice ? "十段增益叠加在本机原厂调音上，每段可调 −15 至 +15 dB。选择「原厂」时十段均为 0 dB。" : "各频点可调 −20 至 +20 dB。"],
  ["sl1.eqReady", "Ready", "就绪"],
  ["sl1.eqUnavailable", "EQ unavailable", "均衡器不可用"],
  ["feature.voice", "Microphones", "麦克风"],
  ["sl1.mac", "Wi-Fi MAC address", "无线 MAC 地址"],
  ["sl1.mic.ready", "Six microphones ready", "六麦就绪"],
  ["sl1.mic.pdm", "PDM microphones ready", "PDM 麦克风就绪"],
  ["sl1.mic.capturing", "Recording", "正在采集"],
  ["sl1.mic.absent", "Array unavailable", "阵列不可用"],
  ["sl1.mic.muted", "Muted", "已静音"],
  ["sl1.dlnaInfo", "Stream MP3 and WAV from a DLNA controller on the same network.", "通过同一局域网中的 DLNA 应用投放 MP3 或 WAV。"],
  ["sl1.networkTime", "Network time", "网络校时"],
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
  ["sl1.ready", "Ready", "就绪"],
  ["sl1.offline", "Stopped", "未运行"],
  ["sl1.absent", "Not installed", "未安装"],
  ["sl1.playing", "Playing", "正在播放"],
  ["sl1.paused", "Paused", "已暂停"],
  ["sl1.loading", "Loading", "正在缓冲"],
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
  ["sl1.lyrics", "Lyrics", "歌词"],
  ["sl1.no-prev", "No earlier track from this sender", "音箱还没有这部手机的上一首"],
  ["sl1.no-next", "No next track queued by the sender", "手机尚未向音箱提供下一首"],
  ["pl.prev", "Previous track", "上一首"],
  ["pl.next", "Next track", "下一首"],
  ["pl.stop", "Stop", "停止"],
  ["sl1.clockWait", "Waiting for network time", "等待网络校时"],
  ["pl.nothing", "Nothing playing", "当前无播放"],
  ["pl.idle", "Idle", "空闲"],
]) {
  STRINGS.en[key] = en;
  STRINGS.zh[key] = zh;
}

function renderReceivers(media) {
  for (const [key, badge] of [["airplay", airplayStatus], ["dlna", dlnaStatus]]) {
    const state = media?.[key]?.state || "offline";
    badge.textContent = t("sl1." + state);
    badge.classList.toggle("on", ["ready", "playing", "paused"].includes(state));
  }
}
const upstreamSensors = renderSensors;
renderSensors = function(s) {
  upstreamSensors(s);
  const status = s.mic === "absent" ? "absent" : s.mic_muted ? "muted" : s.mic;
  const s1 = s.model === "CMCC-S1" || miniS1Speaker;
  const text = t("sl1.mic." + (s1 && status === "ready" ? "pdm" : status || "absent"));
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
  micDetail.textContent = text + (s1 || status === "absent" ? "" : " · 2 × ES7210");
};

const upstreamSystem = renderSystem;
renderSystem = function(s) {
  upstreamSystem(s);
  const stamp = s.time >= 1577836800
    ? new Date(s.time * 1000).toLocaleString(lang, {timeZoneName:"short", hour12:false})
    : t("sl1.clockWait");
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
const upstreamStats = renderStats;
renderStats = function(s) {
  const media = Object.entries(s.media || {});
  boardRemote = media.find(([,r]) => r.state === "playing") ||
    (!s.player.id && media.find(([,r]) => r.state === "paused"));
  upstreamStats(s);
  renderReceivers(s.media);
};
// Apply the overview state even when an independent library refresh completes.
const upstreamTransport = renderTransport;
renderTransport = function() {
  upstreamTransport();
  const locked = !isAdmin();
  const dlna = boardRemote?.[0] === "dlna" ? boardRemote[1] : null;
  for (const [id, available] of [["prev", dlna?.canPrevious], ["next", dlna?.canNext]]) {
    const button = $("np-" + id);
    const canSkip = dlna ? !!available : !!boardRemote || (player.source ? player.count > 1 : songs.length > 1);
    button.disabled = locked || !canSkip;
    button.title = dlna && !canSkip ? t("sl1.no-" + id) : t("pl." + id);
  }
  const lyrics = boardRemote?.[1]?.lyrics || "";
  trackLyrics.hidden = !lyrics;
  if (lyricsText.textContent !== lyrics) {
    trackLyrics.open = false;
    lyricsText.textContent = lyrics;
  }
  lyricsLabel.textContent = t("sl1.lyrics");
  $("np-stop").disabled = locked || (!boardRemote && player.id == null);
  $("np-toggle").disabled = locked || (!boardRemote && !songs.length && player.id == null);
  if (!boardRemote) return;
  const [name, r] = boardRemote;
  const source = mediaNames[name];
  setText("np-title", r.title || source);
  $("np-title").classList.remove("muted");
  setText("np-sub", [r.artist, source, t("sl1." + r.state)].filter(Boolean).join(" · "));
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

initNetworkMusic();
start();

// SPDX-License-Identifier: GPL-2.0-only
"use strict";

// The speaker and the browser both leave the setup network. Keep the link
// usable even when a captive portal stops polling while the phone reconnects.
let wifiJoinGeneration = 0;
async function showWifiResult(join, form, language) {
  const generation = ++wifiJoinGeneration;
  const text = (en, zh, de) => language === "zh" ? zh : language === "de" ? de : en;
  let notice = document.getElementById("wifi-join-result");
  if (!notice) {
    notice = document.createElement("p");
    notice.id = "wifi-join-result";
    notice.setAttribute("role", "status");
  }
  // The network list and its inline form are rebuilt by the next scan.
  const list = document.getElementById(form.id.replace(/-form$/, "-list"));
  (list || form).after(notice);
  function show(message, address) {
    notice.textContent = message;
    if (!address) return;
    const link = document.createElement("a");
    link.href = "http://" + address + "/#wifi";
    link.textContent = address;
    notice.append(" ", link);
  }
  const validIP = ip => /^\d{1,3}(\.\d{1,3}){3}$/.test(ip) && ip.split(".").every(n => Number(n) < 256);
  const connected = text("Connected · Speaker IP", "已连接 · 音箱 IP", "Verbunden · Lautsprecher-IP");
  if (validIP(join.ip)) {
    show(connected, join.ip);
    return true;
  }
  const host = /^[a-z0-9-]{1,63}\.local$/i.test(join.host) ? join.host : "";
  show(text("Join the same Wi-Fi to open", "请连接同一 Wi‑Fi 后打开", "Im selben WLAN öffnen"), host);
  const until = Date.now() + 120000;
  const origins = new Set([location.origin]);
  if (host) origins.add("http://" + host);
  while (join.id && Date.now() < until) {
    await new Promise(resolve => setTimeout(resolve, 2000));
    for (const origin of origins) {
      if (generation !== wifiJoinGeneration) return;
      try {
        const response = await fetch(origin + "/setup-result?id=" + encodeURIComponent(join.id), {
          cache: "no-store", credentials: "omit", redirect: "error", signal: AbortSignal.timeout(2000),
        });
        if (!response.ok) continue;
        const result = await response.json();
        if (generation !== wifiJoinGeneration) return;
        if (result.result === "connected" && validIP(result.ip)) {
          show(connected, result.ip);
          return true;
        }
        if (result.result === "failed") {
          show(text("Check the network name and password.", "连接失败，请核对网络名称和密码。", "Netzwerk und Passwort prüfen."));
          return false;
        }
      } catch {
        // Both addresses may be unavailable during association and DHCP.
      }
    }
  }
  if (generation === wifiJoinGeneration)
    show(text("IP unavailable. Open on the same Wi-Fi", "暂未获取 IP，请在同一 Wi‑Fi 下打开", "IP unbekannt. Im selben WLAN öffnen"), host);
  return false;
}

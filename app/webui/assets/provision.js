// SPDX-License-Identifier: GPL-2.0-only
"use strict";

const form = document.getElementById("wifi");
const statusText = document.getElementById("status");
const button = form.querySelector("button");

async function updateStatus() {
  try {
    const response = await fetch("/setup-wifi", { cache: "no-store", signal: AbortSignal.timeout(3000) });
    if (!response.ok) return;
    const settings = await response.json();
    document.getElementById("speaker-name").textContent = settings.name;
    document.getElementById("networks").replaceChildren(
      ...(settings.networks || []).filter(network => network.security === "wpa2").map(network => {
        const option = document.createElement("option");
        option.value = network.ssid;
        return option;
      })
    );
    button.disabled = false;
    if (settings.result === "failed") statusText.textContent = "连接失败，请核对网络名称和密码后重试。";
  } catch {
    // The hotspot goes offline while the speaker tries to join the network.
  }
}

form.addEventListener("submit", async event => {
  event.preventDefault();
  button.disabled = true;
  statusText.textContent = "";
  try {
    const response = await fetch("/setup-wifi", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-CMCC-Request": "1" },
      body: JSON.stringify({ name: form.elements.ssid.value, password: form.elements.password.value })
    });
    if (!response.ok) throw new Error("暂时无法连接，请检查输入后再试。");
    form.elements.password.value = "";
    statusText.textContent = "切网期间热点会断开，连接失败时会重新出现。";
    const connected = await showWifiResult(await response.json(), form, "zh");
    statusText.textContent = "";
    form.hidden = connected;
    button.disabled = false;
  } catch (err) {
    statusText.textContent = err.message;
    button.disabled = false;
  }
});

updateStatus();

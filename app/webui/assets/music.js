// SPDX-License-Identifier: GPL-2.0-only
"use strict";

function initNetworkMusic() {
  const library = $("songs").closest(".card");
  library.hidden = true;
  const browser = el("div", "card");
  browser.id = "music-browser";
  library.before(browser);
  const text = (zh, en) => lang === "zh" ? zh : en;
  const names = () => ({nas:text("网络曲库", "NAS"), radio:text("电台", "Radio"), netease:text("网易云", "NetEase"), qq:text("QQ 音乐", "QQ Music")});
  const request = (action, data = {}) => boardRequest("music/" + action, data, 15000);
  let source = "nas", dir = "", query = "", entries = [], settings, epoch = 0, timer;
  let selected, pendingLogin, mounted = false;
  const sources = el("div", "seg");
  sources.id = "music-sources";
  sources.setAttribute("role", "group");
  const tools = el("div"), note = el("p", "muted"), results = el("ul", "rows");
  note.id = "music-note";
  note.setAttribute("role", "status");
  results.id = "music-results";
  browser.append(sources, tools, note, results);

  function button(label, fn, cls = "btn ghost") {
    const b = el("button", cls, label);
    b.type = "button";
    b.addEventListener("click", fn);
    return b;
  }
  function field(parent, title, value, type = "text") {
    const label = el("label", "field"), input = el("input");
    input.type = type;
    input.value = value;
    input.autocomplete = "off";
    label.append(el("span", "", title), input);
    parent.append(label);
    return input;
  }
  function reset() {
    epoch++;
    clearTimeout(timer);
    if (pendingLogin) {
      request("cancel", pendingLogin).catch(() => {});
      pendingLogin = null;
    }
    tools.replaceChildren();
    note.textContent = "";
    results.replaceChildren();
    entries = [];
    selected = null;
  }
  function warn(err, token) {
    if (token === epoch) note.textContent = err.message;
  }
  function mark() {
    if (selected) selected.classList.remove("current");
    selected = null;
    if (player.source !== source) return;
    for (const row of results.children) {
      if (row.dataset.id !== player.id) continue;
      row.classList.add("current");
      selected = row;
      break;
    }
  }
  async function pick(item) {
    if (item.folder) return browse(item.id);
    const token = epoch;
    note.textContent = text("正在打开…", "Opening…");
    try {
      await request("play", {source, dir, query, id:item.id});
      if (token === epoch) note.textContent = "";
      expires = 0;
      await refreshPlayer();
    } catch (err) { warn(err, token); }
  }
  function rows(filter = "") {
    const list = entries.filter(item => item.title.toLowerCase().includes(filter.trim().toLowerCase()));
    note.textContent = list.length ? "" : text("没有找到曲目或频道", "No matching tracks or stations");
    const frag = document.createDocumentFragment();
    for (const item of list) {
      const row = el("li");
      row.dataset.id = item.id;
      const play = iconButton(item.folder ? "folder" : "play", item.title, item.folder ? "ghost" : "round");
      play.addEventListener("click", () => pick(item));
      const info = button("", () => pick(item), "pick");
      const meta = [item.artist, item.duration ? fmtTime(item.duration) : "", !item.folder && item.bytes ? fmtBytes(item.bytes) : ""];
      info.append(stack(item.title, meta.filter(Boolean).join(" · ")));
      row.append(play, info);
      frag.append(row);
    }
    results.replaceChildren(frag);
    results.scrollTop = 0;
    mark();
  }
  function filterBar(placeholder) {
    const bar = el("div", "bar"), input = el("input");
    input.type = "search";
    input.placeholder = placeholder;
    input.setAttribute("aria-label", placeholder);
    input.addEventListener("input", () => rows(input.value));
    bar.append(input, el("span", "muted", String(entries.length)));
    tools.append(bar);
  }
  function shareForm() {
    reset();
    const token = epoch;
    const s = settings.share;
    const form = el("form");
    const url = field(form, text("NFS 或 SMB 共享地址", "NFS or SMB share"), s.url || "");
    url.placeholder = "nfs://192.168.1.10/export";
    url.required = true;
    const root = field(form, text("音乐子目录", "Music folder"), s.url ? s.root : "Music");
    const creds = el("div", "credentials");
    const user = field(creds, text("SMB 用户名", "SMB username"), s.user || "");
    const password = field(creds, text("密码", "Password"), "", "password");
    const toggle = () => { creds.hidden = !url.value.trim().startsWith("smb://"); };
    url.addEventListener("input", toggle);
    toggle();
    const actions = el("div", "bar");
    const submit = el("button", "btn pri", text("挂载并保存", "Mount and save"));
    actions.append(submit);
    if (mounted) actions.append(button(text("取消", "Cancel"), () => browse(dir)));
    form.append(creds, actions);
    tools.append(form);
    form.onsubmit = async e => {
      e.preventDefault();
      submit.disabled = true;
      note.textContent = text("正在读取目录…", "Reading folder…");
      const share = {url:url.value.trim(), root:root.value.trim(), user:user.value.trim()};
      try {
        const items = await request("mount", {share:{...share, password:password.value}});
        if (epoch !== token) return;
        settings.share = share;
        mounted = true;
        browse("", items);
      } catch (err) { warn(err, token); }
      finally { submit.disabled = false; }
    };
  }
  async function browse(folder, items) {
    reset();
    const token = epoch;
    dir = folder;
    const bar = el("div", "bar");
    const label = [settings.share.root, dir].filter(Boolean).join("/") || settings.share.url;
    bar.append(el("strong", "", label));
    if (dir) bar.append(button(text("上一级", "Up"), () => browse(dir.split("/").slice(0,-1).join("/")), "link"));
    bar.append(button(text("刷新", "Refresh"), () => browse(dir), "link"));
    bar.append(button(text("设置", "Settings"), shareForm, "link"));
    bar.append(button(text("卸载", "Unmount"), async () => {
      try {
        await request("unmount");
        if (token === epoch) open("nas");
      } catch (err) { warn(err, token); }
    }, "link"));
    tools.append(bar);
    note.textContent = text("正在读取目录…", "Reading folder…");
    try {
      const list = items || await request("list", {source,dir});
      if (token !== epoch) return;
      entries = list;
      filterBar(text("筛选当前文件夹", "Filter folder"));
      rows();
    } catch (err) { warn(err, token); }
  }

  function cloud() {
    const token = epoch;
    const signed = settings[source];
    const bar = el("div", "bar"), qr = el("div");
    qr.id = "music-qr";
    qr.hidden = true;
    const provider = source;
    const buttons = [];
    function toggleButtons(disabled) {
      for (const b of buttons) b.disabled = disabled;
    }
    async function login(method) {
      toggleButtons(true);
      clearTimeout(timer);
      pendingLogin = null;
      qr.hidden = true;
      note.textContent = "";
      try {
        if (signed) {
          await request("logout", {source:provider});
          if (epoch === token) open(source);
          return;
        }
        const data = await request("login", {source:provider, method});
        const session = {source:provider, id:data.id};
        if (token !== epoch) {
          await request("cancel", session);
          return;
        }
        pendingLogin = session;
        const img = el("img"), state = el("p", "meta");
        img.src = data.image;
        img.alt = names()[source];
        const app = provider === "netease" ? text("网易云音乐", "NetEase Music") :
          method === "app" ? text("QQ 音乐 App", "QQ Music") : text("手机 QQ", "QQ");
        state.textContent = text(`请用 ${app} 扫码`, `Scan with ${app}`);
        qr.replaceChildren(img, state, button(text("取消", "Cancel"), () => open(source), "link"));
        qr.hidden = false;
        if (provider === "qq") buttons[method === "app" ? 1 : 0].disabled = false;
        async function check() {
          if (epoch !== token || pendingLogin !== session) return;
          try {
            const status = await request("poll", session);
            if (epoch !== token || pendingLogin !== session) return;
            if (status === "ok") {
              pendingLogin = null;
              return open(source);
            }
            if (status === "canceled") throw new Error(text("已取消登录", "Sign-in canceled"));
            if (status === "expired") throw new Error(text("二维码已过期，请重新扫码", "QR code expired. Try again."));
            if (status === "confirm") state.textContent = text(`请在 ${app} 中确认`, `Confirm in ${app}`);
            timer = setTimeout(check, 2200);
          } catch (err) {
            if (epoch !== token || pendingLogin !== session) return;
            pendingLogin = null;
            request("cancel",session).catch(() => {});
            warn(err,token);
            qr.hidden = true;
            toggleButtons(false);
          }
        }
        timer = setTimeout(check, 2200);
      } catch (err) { warn(err,token); toggleButtons(false); }
    }
    if (provider === "qq" && !signed) {
      buttons.push(button(text("QQ 音乐扫码", "QQ Music QR"), () => login("app"), "btn pri"),
        button(text("手机 QQ 扫码", "QQ QR"), () => login("")));
    } else {
      buttons.push(button(signed ? text("退出登录", "Sign out") : text("扫码登录", "Sign in with QR"), () => login("")));
    }
    bar.append(el("span", "muted", signed ? text("已登录", "Signed in") : text("未登录", "Signed out")), ...buttons);
    const form = el("form", "bar"), input = el("input"), search = el("button", "btn pri", text("搜索", "Search"));
    input.type = "search";
    input.placeholder = text("歌名或歌手", "Song or artist");
    input.setAttribute("aria-label", input.placeholder);
    input.required = true;
    form.append(input, search);
    tools.append(bar, qr, form);
    form.onsubmit = async e => {
      e.preventDefault();
      if (search.disabled) return;
      const keyword = input.value.trim();
      search.disabled = true;
      note.textContent = text("搜索中…", "Searching…");
      try {
        const list = await request("list", {source, query:keyword});
        if (token !== epoch) return;
        query = keyword;
        entries = list;
        rows();
      } catch (err) { warn(err,token); }
      finally { search.disabled = false; }
    };
  }
  async function open(name) {
    reset();
    const token = epoch;
    source = name;
    query = dir = "";
    sources.replaceChildren();
    for (const [key,title] of Object.entries(names())) {
      const tab = button(title, () => open(key), "");
      tab.setAttribute("aria-pressed", String(key === source));
      sources.append(tab);
    }
    try {
      if (source === "radio") {
        const list = await request("list", {source});
        if (epoch !== token) return;
        entries = list;
        filterBar(text("搜索电台", "Find station"));
        rows();
        return;
      }
      const data = await request("settings");
      if (epoch !== token) return;
      settings = data;
      mounted = !!settings.share.url;
      if (source === "nas") return mounted ? browse("") : shareForm();
      cloud();
    } catch (err) { warn(err,token); }
  }
  const previousView = showView;
  // The network library replaces the original RAM upload drop target.
  initUpload = function() {};
  showView = function(name) {
    previousView(name);
    if (view === "music") open(source);
    else reset();
  };
  const previousLang = setLang;
  setLang = function(l) {
    previousLang(l);
    if (view === "music") open(source);
  };
  const previousTransport = renderTransport;
  renderTransport = function() {
    previousTransport();
    mark();
    if (!player.source) {
      if (!songs.length) setText("p-state", text("选择曲目或电台", "Pick a track or station"));
      return;
    }
    const busy = player.state === "loading";
    const label = player.error || (busy ? text("连接中…", "Connecting…") : t(player.state === "playing" ? "pl.playing" : "pl.paused"));
    const subtitle = [names()[player.source], player.artist, label].filter(Boolean).join(" · ");
    setText("p-state", subtitle);
    if (!boardRemote) setText("np-sub", subtitle);
    $("p-toggle").disabled = busy;
    $("p-next").disabled = $("p-prev").disabled = player.count < 2;
    $("p-bar").classList.toggle("idle", !player.duration);
    if (!player.duration) setText("p-dur", player.source === "radio" ? text("直播", "Live") : DASH);
  };
  const previousToggle = togglePlay;
  togglePlay = function() {
    if (player.source && player.state === "error") return playerCommand("resume");
    return previousToggle();
  };
}

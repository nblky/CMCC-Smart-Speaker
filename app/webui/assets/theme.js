// SPDX-License-Identifier: GPL-2.0-only
/* Theme and language before the first paint: the stored choice, else the system's and the browser's. */
(function () {
  var t = null, l = null;
  try { t = localStorage.getItem('theme'); l = localStorage.getItem('lang'); } catch (e) {}
  if (t == null) t = 'dark';
  if (t !== 'light' && t !== 'dark') t = matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  document.documentElement.dataset.theme = t;
  if (l !== 'en' && l !== 'de') {
    var first = (navigator.languages || [navigator.language || '']).filter(function (x) { return /^(de|en)\b/i.test(x); })[0];
    l = /^de/i.test(first || '') ? 'de' : 'en';
  }
  document.documentElement.lang = l;
})();

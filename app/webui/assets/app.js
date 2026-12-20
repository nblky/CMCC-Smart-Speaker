// SPDX-License-Identifier: GPL-2.0-only
'use strict';

/* ---------- helpers ---------- */

const $ = (id) => document.getElementById(id);
const SVG_NS = 'http://www.w3.org/2000/svg';

/* Create an element; API strings only ever enter the DOM as text nodes. */
function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

function svg(tag, attrs) {
  const e = document.createElementNS(SVG_NS, tag);
  for (const k in attrs) e.setAttribute(k, attrs[k]);
  return e;
}

/* One of the <symbol> icons at the top of the page. */
function icon(name) {
  const s = svg('svg', { class: 'i', 'aria-hidden': 'true' });
  s.appendChild(svg('use', { href: '#i-' + name }));
  return s;
}

function setIcon(btn, name) { btn.querySelector('use').setAttribute('href', '#i-' + name); }

function iconButton(name, label, cls) {
  const b = el('button', 'ib ' + cls);
  b.title = label;
  b.setAttribute('aria-label', label);
  b.append(icon(name));
  return b;
}

/* A name over a line of details, so narrow screens keep both. */
function stack(name, ...meta) {
  const s = el('span', 'stack'), m = el('span', 'meta');
  m.append(...meta);
  s.append(el('span', 'name', name), m);
  return s;
}

/* Four signal bars for a level in dBm. */
function bars(dbm) {
  const lit = dbm == null ? 0 : dbm >= -55 ? 4 : dbm >= -67 ? 3 : dbm >= -78 ? 2 : 1;
  const s = svg('svg', { class: 'bars', viewBox: '0 0 20 16', 'aria-hidden': 'true' });
  for (let i = 0; i < 4; i++) {
    s.appendChild(svg('rect', { x: i * 5.4, y: 12 - i * 4, width: 3.8, height: 4 + i * 4, rx: 1, class: i < lit ? 'on' : '' }));
  }
  return s;
}

function setText(id, text) { $(id).textContent = text; }
function setBar(id, frac) { $(id).style.width = (100 * Math.min(1, Math.max(0, frac || 0))).toFixed(1) + '%'; }

const DASH = '–';               /* shown for values the device reports as null */

/* ---------- language ---------- */

/*
 * English is the source and the fallback. The markup's texts are read from the page itself the first time
 * (data-i18n: the element's HTML; data-i18n-aria, -title, -ph: that attribute); the ones built here are in
 * STRINGS.en. A key missing in a language falls back to English, one missing there shows as the key.
 * Services and settings are named as the firmware names them: "feature.<service>", "<feature>.<key>",
 * with ":help" for the explanation and "=<value>" for the name of a value; one without a text here shows
 * with the device's own name and description. Device messages are English: API_TEXT has the known ones.
 */
const STRINGS = {
  "en": {
    "com.online": "Online",
    "com.offline": "Offline",
    "com.error": "Error",
    "com.unreachable": "Device unreachable",
    "com.retrying": "Device unreachable, retrying…",
    "com.deviceError": "Device error: {0}",
    "com.on": "On",
    "com.off": "Off",
    "com.running": "Running",
    "com.notRunning": "Not running",
    "com.saved": "Saved",
    "com.really": "Really?",
    "com.scanning": "Scanning…",
    "com.rebooting": "Rebooting…",
    "com.restarting": "The speaker is restarting. The page reconnects by itself.",
    "com.usbOnlyHint": "Over the USB cable only",
    "com.volumePct": "Volume {0} %",
    "com.volumeOff": "Volume service is off",
    "com.mutedNote": "muted",
    "com.unmute": "Unmute",
    "theme": "Theme: {0}",
    "theme.change": "Theme: {0}. Change",
    "theme.auto": "auto",
    "theme.light": "light",
    "theme.dark": "dark",
    "dur.day": "{0} d {1} h",
    "dur.days": "{0} d {1} h",
    "dur.hm": "{0} h {1} min",
    "dur.ms": "{0} min {1} s",
    "ago.now": "just now",
    "ago.s": "{0} s ago",
    "ago.min": "{0} min ago",
    "ago.h": "{0} h ago",
    "wait.min": "{0} min",
    "wait.s": "{0} s",
    "ov.muted": "Muted",
    "ov.live": "Live",
    "pl.playing": "Playing",
    "pl.paused": "Paused",
    "pl.stopped": "Stopped",
    "pl.pause": "Pause",
    "pl.pick": "Pick a song from the library",
    "pl.idle": "Player is idle",
    "pl.empty": "The library is empty",
    "mu.delete": "Delete",
    "mu.deleteAsk": "Delete?",
    "mu.song": "{0} song",
    "mu.songs": "{0} songs",
    "mu.of": "{0} of {1}",
    "up.waiting": "Waiting",
    "up.decoding": "Decoding…",
    "up.cannot": "Cannot decode this file",
    "up.full": "library full (needs {0})",
    "up.uploading": "Uploading {0} %",
    "up.done": "Done",
    "wf.connected": "Connected",
    "wf.unavailable": "Unavailable",
    "wf.notConnected": "Not connected",
    "wf.hidden": "Hidden network",
    "wf.none": "No network",
    "wf.absent": "No Wi-Fi interface (Wi-Fi service off?)",
    "wf.savedNone": "none",
    "wf.wpa2Only": "WPA2-Personal only",
    "wf.sec.open": "Open",
    "wf.sec.enterprise": "Enterprise",
    "wf.noneFound": "No networks found",
    "wf.lineBreaks": "Line breaks are not allowed",
    "wf.joining": "Saved, joining {0}…",
    "wf.forgetAsk": "Really forget?",
    "wf.forgotten": "Network forgotten",
    "bt.absent": "Not present (Bluetooth driver off?)",
    "bt.speakerOff": "Off (Bluetooth speaker service)",
    "bt.ready": "Ready",
    "bt.stopPairing": "Stop pairing",
    "bt.speakerIsOff": "The Bluetooth speaker is off",
    "bt.noName": "(no name)",
    "bt.forget": "Forget",
    "bt.forgotten": "Forgotten: {0}",
    "bt.connected": "connected",
    "bt.pairedOne": "paired",
    "bt.noPhone": "No phone paired",
    "bt.noneFound": "No devices found",
    "bt.pairEnded": "Pairing mode ended",
    "bt.pairOn": "Pairing mode on: pair the phone now",
    "cfg.afterReboot": "after reboot",
    "cfg.default": "Default",
    "cfg.reset": "Back to the default",
    "cfg.setReplace": "set (type to replace)",
    "cfg.unset": "unset",
    "cfg.other": "Other…",
    "cfg.tzAria": "Time zone as a POSIX TZ string",
    "bk.ask": "Restore this backup?",
    "bk.askYes": "Restore",
    "bk.staged": "Backup checked: it applies at the next restart",
    "bk.tooLarge": "Larger than a backup can be (64 MB)",
    "vc.usbOnly": "USB only",
    "vc.removeAsk": "Really remove?",
    "vc.listening": "Listening",
    "vc.nothing": "Nothing listens: the microphones service is off. Switch it on under Assistant, then reboot.",
    "vc.fixed": "{0} (fixed)",
    "vc.notHeard": "not heard yet",
    "vc.heard": "heard {0}",
    "vc.times": "{0} times",
    "vc.understood": "understood",
    "vc.notUnderstood": "not understood",
    "vc.timer": "Timer",
    "vc.alarm": "Alarm",
    "vc.ringing": "Ringing",
    "vc.timerOf": "Set for {0}",
    "vc.once": "Once",
    "vc.waitsClock": "Waits for the clock",
    "vc.notRunning": "The assistant is not running.",
    "vc.usbShown": "Shown over the USB network only.",
    "vc.noAnswer": "The assistant did not answer",
    "vc.btnDown": "Volume down",
    "vc.btnMic": "Microphone button",
    "vc.btnUp": "Volume up",
    "vc.btnAction": "Action button",
    "vc.quote": "“{0}”",
    "vc.ready": "Ready",
    "vc.thinking": "Thinking",
    "vc.speaking": "Speaking",
    "vc.dirNear": "{0}° · {1}",
    "vc.near.down": "near Volume down",
    "vc.near.mic": "near the microphone button",
    "vc.near.up": "near Volume up",
    "vc.near.action": "near Action",
    "vc.ttsPrepare": "Preparing phrases: {0} of {1}",
    "vc.ariaOff": "The microphones are off.",
    "vc.ariaVoice": "Voice from {0} degrees, {1}.",
    "vc.ariaLoud": "Loudest direction: {0} degrees, {1} dB over the noise.",
    "vc.ariaBeam": "Beam in use: {0} degrees.",
    "vc.ariaRing": "The light ring is lit toward the voice.",
    "act.volume_set": "Volume",
    "act.volume_change": "Louder or quieter",
    "act.volume_get": "Volume query",
    "act.volume_mute": "Mute",
    "act.stop": "Stop",
    "act.media": "Music",
    "act.timer_set": "Set timer",
    "act.unmatched": "Not understood",
    "act.timer_cancel": "Cancel timer",
    "act.timer_list": "Timer query",
    "act.alarm_set": "Set alarm",
    "act.alarm_cancel": "Cancel alarm",
    "act.alarm_list": "Alarm query",
    "act.time_get": "Time",
    "act.date_get": "Date",
    "act.weather": "Weather",
    "day.mon": "Mon",
    "day.tue": "Tue",
    "day.wed": "Wed",
    "day.thu": "Thu",
    "day.fri": "Fri",
    "day.sat": "Sat",
    "day.sun": "Sun",
    "ov.ttsPrepare": "The voice is preparing its phrases ({0} of {1})",
    "busy.prepare": "The voice is preparing its phrases ({0} of {1}). This keeps the processor busy for a few minutes; voice commands still work meanwhile.",
    "wz.done": "Done",
    "wz.step": "Step {0} of {1} · {2}",
    "wz.finish": "Finish",
    "wz.found": "Found",
    "wz.notFound": "Not found",
    "wz.missWifi": "without the Wi-Fi firmware there is no Wi-Fi and no Bluetooth",
    "wz.missDsp": "without the tuning the speaker plays untuned",
    "wz.missJoin": ", and ",
    "wz.missing": "Restore a backup, or skip: {0}.",
    "wz.notSaved": "Not saved",
    "wz.wifiNow": "Connected to {0}.",
    "wz.wifiSaved": "Saved network: {0}. Not connected (yet).",
    "wz.wifiNone": "No network set up yet. Scan and pick yours.",
    "wz.sumFiles": "Wi-Fi firmware and speaker tuning kept",
    "wz.sumFilesNo": "incomplete: restore a backup under Backup and storage",
    "wz.dataReady": "Your settings and data are kept apart from the system already.",
    "wz.dataPending": "Set up: your settings and data move there at the next restart.",
    "wz.sumDataReady": "kept apart from the system",
    "wz.sumDataPending": "set up: they move at the restart",
    "wz.sumDataUnused": "not set up: updates need it",
    "wz.sumDataNone": "no place of their own: they stay with the system",
    "wz.sumImage": "you confirmed the download",
    "wz.sumImageNot": "not downloaded yet",
    "wz.sumLogin": "{0}, with a {1}",
    "wz.sumLoginNone": "none: the web interface is open",
    "wz.protected": "Protected",
    "wz.open": "Open",
    "wz.sumWifiNone": "no network set up",
    "wz.skipped": "Skipped",
    "wz.set": "Set",
    "wz.noKey": "No key",
    "scope.off": "Off",
    "scope.wifi": "Wi-Fi only",
    "scope.all": "Wi-Fi and USB",
    "kind.pin": "PIN",
    "kind.password": "password",
    "login.pin": "PIN",
    "login.password": "Password",
    "login.retry": "{0}: try again in {1}",
    "auth.pin": "PIN",
    "auth.password": "Password",
    "auth.newPin": "New PIN",
    "auth.newPassword": "New password",
    "auth.unchanged": "unchanged",
    "auth.curPin": "Current PIN",
    "auth.curPassword": "Current password",
    "auth.pinRule": "A PIN has digits only, at least 6.",
    "auth.passwordRule": "A password needs at least 10 characters: letters, digits and symbols, no umlauts.",
    "auth.differ": "The two entries differ.",
    "auth.needPin": "Enter a PIN.",
    "auth.needPassword": "Enter a password.",
    "auth.needAgain": "Enter it once more.",
    "auth.needCurPin": "Enter the current PIN first.",
    "auth.needCurPassword": "Enter the current password first.",
    "auth.nothing": "Change something to save it.",
    "pw.show": "Show what was typed",
    "dbg.noPrevious": "No log from a previous boot: pstore only keeps one across a warm reboot.",
    "fb.downloadName": "Download {0}",
    "fb.empty": "Empty",
    "fb.first": "{0}  (first 256 KB)",
    "fb.binary": "Binary file: use Download.",
    "fb.emptyFile": "(empty)",
    "svc.onAfter": "On after reboot",
    "svc.offAfter": "Running · off after reboot",
    "cfg.help": "Explanation",
    "ov.sig1": "weak signal",
    "ov.sig2": "fair signal",
    "ov.sig3": "good signal",
    "ov.sig4": "strong signal",
    "ov.none": "None",
    "ov.timer": "Timer {0}",
    "ov.alarm": "Alarm {0}",
    "ov.vaDownloading": "Downloading {0} %",
    "snd.level": "Level {0}",
    "listen.askYes": "Open to all networks",
    "webui.listen:ask": "Open this page to all networks?",
    "webui.listen:askText": "Everyone on your Wi-Fi can then open this page and use the volume and the music. Without a login nobody is asked who they are, and nothing is encrypted on the way.",
    "sec.open": "Open to the Wi-Fi without a login: {0}",
    "dev.name:help": "What phones and computers show for the speaker, for Bluetooth and AirPlay alike.",
    "dev.nameBoth": "One name for both",
    "dev.both": "Bluetooth shows “{0}”, AirPlay “{1}”. A name saved here is for both.",
    "vc.nothingBoot": "The microphones start after a reboot.",
    "vc.nothingDown": "The microphones service is on but does not run. The kernel log under Diagnostics may say why.",
    "sys.rebootQ": "Restart the speaker?",
    "sys.rebootText": "Music, timers and alarms stop until it is back, in about a minute. The page reconnects by itself.",
    "wz.saveNext": "Save and continue",
    "wz.whyImage": "Tick that you saved the file, or skip.",
    "wz.whyData": "Tick the box, or skip.",
    "wz.whyWifi": "Join a network first, or skip.",
    "wz.whyName": "Type a name, or skip.",
    "wz.sumKeyNone": "none: the assistant does what it knows by itself",
    "feature.voice": "Microphones",
    "feature.voice:help": "Listens in the direction of whoever speaks, and for the wake word.",
    "feature.volume": "System volume",
    "feature.volume:help": "One volume for the speaker: the buttons, phones and this page set it. Off: the speaker stays at the level the driver starts with.",
    "feature.dsp": "Speaker tuning",
    "feature.dsp:help": "Off: the speaker plays untuned, and the tone controls have no effect.",
    "feature.aux": "Aux input",
    "feature.aux:help": "Music from the 3.5 mm jack plays on the speaker. The phone or TV volume sets the level, the speaker volume works on top.",
    "aux.mode": "Mode",
    "aux.mode=off": "Off",
    "aux.mode=auto": "Automatic",
    "aux.mode=tv": "TV",
    "aux.mode:help": "Automatic: plays when music arrives at the jack and stops after 10 s of silence. TV: plays all the time with the least delay, so speech stays in sync with the picture.",
    "speaker.channel": "Channel",
    "speaker.channel=stereo": "Stereo",
    "speaker.channel=left": "Left",
    "speaker.channel=right": "Right",
    "speaker.channel:help": "Stereo mixes both channels; Left or Right plays only that one, for two Echos as a stereo pair. Applies to every source.",
    "speaker.output": "Output",
    "speaker.output=speaker": "Speaker",
    "speaker.output=jack": "3.5 mm jack",
    "speaker.output:help": "With the 3.5 mm jack as output, the speaker is silent and the aux input is off.",
    "feature.ring": "Light ring",
    "feature.ring:help": "Red while the microphones are muted, volume changes, Bluetooth pairing mode.",
    "feature.bootanim": "Start animation",
    "feature.bootanim:help": "The ring turns while the speaker starts.",
    "feature.visualizer": "Sound display",
    "feature.visualizer:help": "The other displays of the ring take priority.",
    "feature.wifi": "Wi-Fi",
    "feature.bluetooth": "Bluetooth speaker",
    "feature.airplay": "AirPlay receiver",
    "feature.airplay:help": "iPhones, iPads and Macs on the Wi-Fi network play on the speaker. Needs Wi-Fi.",
    "feature.assistant": "Voice assistant",
    "feature.webui": "Web interface",
    "feature.webui:help": "This page and its API, on port 80.",
    "feature.webui:ask": "Switch the web interface off?",
    "feature.webui:askYes": "Switch off",
    "volume.initial": "Volume after a start",
    "volume.initial:help": "In percent of the range up to the maximum volume.",
    "volume.max_attenuation": "Maximum volume",
    "volume.max_attenuation:full": "Full",
    "volume.max_attenuation:help": "How loud the speaker gets at full volume. Full is the loudest it plays.",
    "volume.sound": "Tone on volume buttons",
    "volume.sound:help": "A short tone at the new level when the buttons change the volume.",
    "volume.keepalive": "Avoid clicks (faint hiss)",
    "volume.keepalive:help": "On: sounds start at once without a click, with a faint hiss between them. Off: silent between sounds, with a click as one starts.",
    "volume.ring": "Show volume changes",
    "volume.ring:help": "An arc on the ring whenever the volume changes.",
    "dsp.bass": "Bass",
    "dsp.bass:help": "Below 120 Hz.",
    "dsp.mid": "Mids",
    "dsp.mid:help": "Around 800 Hz.",
    "dsp.treble": "Treble",
    "dsp.treble:help": "Above 6 kHz.",
    "dsp.boost": "Loudness boost",
    "dsp.boost:help": "Louder at the same volume; the limiter of the speaker tuning still holds the peaks.",
    "ring.auto_brightness": "Dim in the dark",
    "ring.auto_brightness:help": "The ring follows the light sensor. Off: always full brightness.",
    "ring.min_brightness": "Brightness in the dark",
    "ring.min_brightness:help": "What the ring dims down to, in percent of full.",
    "visualizer.style": "Style",
    "visualizer.style=level": "Level",
    "visualizer.style=spectrum": "Spectrum",
    "visualizer.style:help": "Level: an arc that grows with the music, green to red. Spectrum: seven bands, bass to treble, red to violet.",
    "wifi.country": "Country",
    "wifi.country:placeholder": "e.g. DE",
    "wifi.country:help": "The two letters of your country (ISO 3166, such as DE, GB or US), for the channels and power allowed there.",
    "bluetooth.name": "Name",
    "bluetooth.name:help": "What phones show for the speaker.",
    "bluetooth.pair_seconds": "Pairing time",
    "bluetooth.pair_seconds:help": "How long the speaker stays visible once pairing mode starts.",
    "bluetooth.sound": "Sounds",
    "bluetooth.sound:help": "Soft sounds while pairing mode runs, a chime when a phone pairs or connects.",
    "airplay.name": "Name",
    "airplay.name:help": "What iPhones and Macs show for the speaker. A % sign is left out.",
    "webui.listen": "Reachable from",
    "webui.listen=usb": "USB only",
    "webui.listen=any": "All networks",
    "webui.listen:help": "USB only: just the computer on the cable. All networks: everyone on the Wi-Fi too; set a login then, and prefer a password.",
    "webui.storage_mb": "Memory for the music library",
    "webui.storage_mb:help": "About 11 minutes of music per 128 MB. The library is in RAM and empty after a reboot.",
    "tz.utc": "UTC",
    "tz.london": "London, Dublin, Lisbon",
    "tz.berlin": "Berlin, Paris, Madrid, Rome",
    "tz.helsinki": "Helsinki, Athens, Kyiv",
    "tz.istanbul": "Istanbul, Moscow, Riyadh",
    "tz.dubai": "Dubai",
    "tz.india": "India",
    "tz.bangkok": "Bangkok, Jakarta",
    "tz.beijing": "Beijing, Singapore, Perth",
    "tz.tokyo": "Tokyo, Seoul",
    "tz.sydney": "Sydney, Melbourne",
    "tz.auckland": "Auckland",
    "tz.saopaulo": "São Paulo, Buenos Aires",
    "tz.newyork": "New York, Toronto",
    "tz.chicago": "Chicago",
    "tz.denver": "Denver",
    "tz.phoenix": "Phoenix",
    "tz.la": "Los Angeles, Vancouver",
    "tz.anchorage": "Anchorage",
    "tz.honolulu": "Honolulu"
  },
  "de": {
    "com.online": "Online",
    "com.offline": "Offline",
    "com.error": "Fehler",
    "com.unreachable": "Gerät nicht erreichbar",
    "com.retrying": "Gerät nicht erreichbar, neuer Versuch läuft…",
    "com.deviceError": "Fehler am Gerät: {0}",
    "com.on": "An",
    "com.off": "Aus",
    "com.running": "Läuft",
    "com.notRunning": "Läuft nicht",
    "com.saved": "Gespeichert",
    "com.really": "Wirklich?",
    "com.scanning": "Suche läuft…",
    "com.rebooting": "speaker startet neu…",
    "com.restarting": "Der speaker startet neu. Die Seite verbindet sich von selbst wieder.",
    "com.usbOnlyHint": "Nur über das USB-Kabel",
    "com.skip": "Zum Inhalt springen",
    "com.volume": "Lautstärke",
    "com.volumePct": "Lautstärke {0} %",
    "com.volumeOff": "Der Lautstärkedienst ist aus",
    "com.mutedNote": "stumm",
    "com.mute": "Stummschalten",
    "com.unmute": "Ton einschalten",
    "com.connecting": "Wird verbunden…",
    "com.language": "Sprache",
    "com.logout": "Abmelden",
    "com.pending": "Einige Änderungen werden erst nach einem Neustart wirksam.",
    "com.rebootNow": "Jetzt neu starten",
    "gst.title": "Nur über das USB-Kabel",
    "com.advanced": "Erweitert",
    "com.save": "Speichern",
    "com.remove": "Entfernen",
    "com.scan": "Suchen",
    "com.cancel": "Abbrechen",
    "com.settings": "Einstellungen",
    "com.refresh": "Aktualisieren",
    "com.download": "Herunterladen",
    "com.close": "Schließen",
    "theme": "Design: {0}",
    "theme.change": "Design: {0}. Ändern",
    "theme.auto": "System",
    "theme.light": "Hell",
    "theme.dark": "Dunkel",
    "dur.day": "1 Tag {1} Std.",
    "dur.days": "{0} Tage {1} Std.",
    "dur.hm": "{0} Std. {1} Min.",
    "dur.ms": "{0} Min. {1} Sek.",
    "ago.now": "gerade eben",
    "ago.s": "vor {0} Sek.",
    "ago.min": "vor {0} Min.",
    "ago.h": "vor {0} Std.",
    "wait.min": "{0} Min.",
    "wait.s": "{0} Sek.",
    "nav.label": "Bereiche",
    "nav.menu": "Menü",
    "nav.close": "Menü schließen",
    "nav.shortcuts": "Schnellzugriff",
    "nav.more": "Mehr",
    "nav.speaker": "Lautsprecher",
    "nav.connections": "Verbindungen",
    "nav.device": "Gerät",
    "nav.overview": "Übersicht",
    "nav.music": "Musik",
    "nav.sound": "Klang",
    "nav.voice": "Sprachsteuerung",
    "nav.ring": "Lichtring",
    "nav.wifi": "WLAN",
    "nav.home": "Smart Home",
    "nav.security": "Sicherheit",
    "nav.debug": "Diagnose",
    "nav.files": "Dateien",
    "nav.storage": "Sicherung und Speicher",
    "ov.next": "Nächster Timer oder Wecker",
    "ov.none": "Keiner",
    "ov.timer": "Timer {0}",
    "ov.alarm": "Wecker {0}",
    "ov.sig1": "schwaches Signal",
    "ov.sig2": "mäßiges Signal",
    "ov.sig3": "gutes Signal",
    "ov.sig4": "starkes Signal",
    "ov.vaDownloading": "Download {0} %",
    "ov.lead": "Alles Wichtige zu deinem speaker auf einen Blick.",
    "ov.cores": "Kerne, MHz",
    "ov.max": "Maximum",
    "ov.load": "Last",
    "ov.memory": "Arbeitsspeicher",
    "ov.used": "Belegt",
    "ov.total": "Gesamt",
    "ov.temps": "Temperaturen",
    "ov.uptime": "Laufzeit",
    "ov.clock": "Uhrzeit (UTC)",
    "ov.lightVis": "Licht (sichtbar)",
    "ov.lightIr": "Licht (Infrarot)",
    "ov.usb": "USB-Netzwerk",
    "ov.rx": "Empfangen",
    "ov.tx": "Gesendet",
    "ov.rxTotal": "Empfangen gesamt",
    "ov.txTotal": "Gesendet gesamt",
    "ov.rails": "Versorgungsspannungen",
    "ov.muted": "Stumm",
    "ov.live": "Aktiv",
    "pl.play": "Abspielen",
    "pl.pause": "Pause",
    "pl.prev": "Vorheriger Titel",
    "pl.next": "Nächster Titel",
    "pl.stop": "Stopp",
    "pl.seek": "Wiedergabeposition",
    "pl.nothing": "Es läuft nichts",
    "pl.playing": "Läuft",
    "pl.paused": "Pausiert",
    "pl.stopped": "Gestoppt",
    "pl.pick": "Wähle einen Titel aus der Bibliothek",
    "pl.idle": "Player bereit",
    "pl.empty": "Die Bibliothek ist leer",
    "mu.lead": "Zieh Musik auf die Seite und spiel sie auf dem speaker ab.",
    "mu.library": "Bibliothek",
    "mu.drop": "Audiodateien hierher ziehen oder <b>auswählen</b>",
    "mu.empty": "Noch keine Titel.",
    "mu.note": "Dein Browser wandelt die Titel um, der speaker behält sie bis zum nächsten Neustart im Arbeitsspeicher.",
    "mu.add": "Titel hinzufügen",
    "mu.choose": "<b>Audiodateien auswählen</b>",
    "mu.delete": "Löschen",
    "mu.deleteAsk": "Löschen?",
    "mu.song": "{0} Titel",
    "mu.songs": "{0} Titel",
    "mu.of": "{0} von {1}",
    "up.waiting": "Wartet",
    "up.decoding": "Wird umgewandelt…",
    "up.cannot": "Diese Datei kann der Browser nicht umwandeln",
    "up.full": "Bibliothek voll ({0} nötig)",
    "up.uploading": "Wird hochgeladen: {0} %",
    "up.done": "Fertig",
    "snd.lead": "Lautstärke, Klangregelung und Klangabstimmung des Lautsprechers.",
    "snd.ringNote": "Ob der Lichtring Lautstärkeänderungen anzeigt, stellst du unter <a href=\"#ring\">Lichtring</a> ein.",
    "snd.tone": "Klangregelung",
    "snd.flat": "Neutral",
    "snd.toneNote": "Wirkt zusätzlich zur Klangabstimmung. Änderungen hörst du sofort.",
    "snd.level": "Pegel {0}",
    "vc.assistant": "Assistent",
    "vc.listen": "Zuhören",
    "vc.beamsAria": "Der speaker von oben und wie laut es aus jeder Richtung ist",
    "vc.direction": "Richtung",
    "vc.snr": "Rauschabstand",
    "vc.quote": "„{0}“",
    "vc.hint": "Der speaker von oben: oben die Leiser-Taste, rechts die Mikrofontaste, unten die Lauter-Taste, links die Aktionstaste. Jede Kachel steht für eine Richtung, in die die Mikrofone hören; sie füllt sich, wenn von dort ein Geräusch kommt. Die umrandete Kachel ist gerade aktiv.",
    "vc.lgLevel": "Rauschabstand je Richtung",
    "vc.lgBeam": "Genutzte Richtung",
    "vc.lgVoice": "Stimme",
    "vc.send": "Senden",
    "vc.timers": "Timer und Wecker",
    "vc.noTimers": "Kein Timer läuft, kein Wecker ist gestellt.",
    "vc.timeAlarms": "Zeitzone und Weckerlautstärke",
    "vc.usbOnly": "Nur über USB",
    "vc.removeAsk": "Wirklich entfernen?",
    "vc.listening": "Hört zu",
    "vc.nothing": "Die Mikrofone hören nicht zu: Der Dienst „Mikrofone“ ist aus. Schalte ihn unter „Assistent“ ein und starte den speaker neu.",
    "vc.fixed": "{0} (fest)",
    "vc.notHeard": "noch nicht gehört",
    "vc.heard": "{0} gehört",
    "vc.times": "{0}-mal",
    "vc.understood": "verstanden",
    "vc.notUnderstood": "nicht verstanden",
    "vc.timer": "Timer",
    "vc.alarm": "Wecker",
    "vc.ringing": "Klingelt",
    "vc.timerOf": "Gestellt auf {0}",
    "vc.once": "Einmalig",
    "vc.waitsClock": "Wartet auf die Uhrzeit",
    "vc.notRunning": "Der Assistent läuft nicht.",
    "vc.usbShown": "Nur über das USB-Netzwerk sichtbar.",
    "vc.noAnswer": "Der Assistent hat nicht geantwortet",
    "vc.btnDown": "Leiser-Taste",
    "vc.btnMic": "Mikrofontaste",
    "vc.btnUp": "Lauter-Taste",
    "vc.btnAction": "Aktionstaste",
    "vc.ready": "Bereit",
    "vc.thinking": "Denkt nach",
    "vc.speaking": "Spricht",
    "vc.dirNear": "{0}° · {1}",
    "vc.near.down": "bei der Leiser-Taste",
    "vc.near.mic": "bei der Mikrofontaste",
    "vc.near.up": "bei der Lauter-Taste",
    "vc.near.action": "bei der Aktionstaste",
    "vc.nothingBoot": "Die Mikrofone starten nach einem Neustart.",
    "vc.nothingDown": "Der Dienst „Mikrofone“ ist an, läuft aber nicht. Warum, steht womöglich im Kernel-Protokoll unter „Diagnose“.",
    "vc.ttsPrepare": "Sätze werden vorbereitet: {0} von {1}",
    "vc.ariaOff": "Die Mikrofone sind aus.",
    "vc.ariaVoice": "Stimme aus {0} Grad, {1}.",
    "vc.ariaLoud": "Am lautesten: {0} Grad, {1} dB Rauschabstand.",
    "vc.ariaBeam": "Genutzte Richtung: {0} Grad.",
    "vc.ariaRing": "Der Lichtring leuchtet zur Stimme hin.",
    "ov.ttsPrepare": "Die Sprachausgabe bereitet ihre Sätze vor ({0} von {1})",
    "busy.prepare": "Die Sprachausgabe bereitet ihre Sätze vor ({0} von {1}). Der Prozessor ist dabei einige Minuten ausgelastet; die Sprachbefehle funktionieren trotzdem.",
    "act.volume_set": "Lautstärke",
    "act.volume_change": "Lauter/leiser",
    "act.volume_get": "Lautstärkeabfrage",
    "act.volume_mute": "Stummschaltung",
    "act.stop": "Stopp",
    "act.media": "Musik",
    "act.timer_set": "Timer stellen",
    "act.unmatched": "Nicht verstanden",
    "act.timer_cancel": "Timer löschen",
    "act.timer_list": "Timerabfrage",
    "act.alarm_set": "Wecker stellen",
    "act.alarm_cancel": "Wecker löschen",
    "act.alarm_list": "Weckerabfrage",
    "act.time_get": "Uhrzeit",
    "act.date_get": "Datum",
    "act.weather": "Wetter",
    "day.mon": "Mo",
    "day.tue": "Di",
    "day.wed": "Mi",
    "day.thu": "Do",
    "day.fri": "Fr",
    "day.sat": "Sa",
    "day.sun": "So",
    "lr.lead": "Was die zwölf LEDs oben anzeigen und wie hell sie leuchten.",
    "lr.now": "Aktuell",
    "lr.light": "Lichtsensor (Rohwert)",
    "lr.red": "Rundum rot: Die Mikrofone sind mit der Taste oben stummgeschaltet.",
    "lr.vizNote": "Der Ring leuchtet im Takt von allem, was der Lautsprecher abspielt.",
    "lr.ring": "Ring",
    "wf.lead": "Das Netzwerk, mit dem sich der speaker bei jedem Start verbindet.",
    "wf.network": "Netzwerk",
    "wf.band": "Frequenzband",
    "wf.rate": "Datenrate",
    "wf.saved": "Gespeichertes Netzwerk",
    "wf.other": "Anderes…",
    "wf.forget": "Netzwerk entfernen",
    "wf.ssid": "Netzwerkname",
    "wf.pass": "WLAN-Passwort",
    "wf.connect": "Verbinden",
    "wf.note": "WPA2-Personal. Der speaker speichert das Netzwerk und verbindet sich bei jedem Start damit.",
    "wf.connected": "Verbunden",
    "wf.unavailable": "Nicht verfügbar",
    "wf.notConnected": "Nicht verbunden",
    "wf.hidden": "Verborgenes Netzwerk",
    "wf.none": "Kein Netzwerk",
    "wf.absent": "Keine WLAN-Schnittstelle (WLAN-Dienst aus?)",
    "wf.savedNone": "keins",
    "wf.wpa2Only": "Nur WPA2-Personal",
    "wf.sec.open": "Offen",
    "wf.sec.enterprise": "Enterprise",
    "wf.radio": "WLAN-Funk",
    "wf.noneFound": "Keine Netzwerke gefunden",
    "wf.lineBreaks": "Zeilenumbrüche sind nicht erlaubt",
    "wf.joining": "Gespeichert. Verbindung mit {0} läuft…",
    "wf.forgetAsk": "Wirklich entfernen?",
    "wf.forgotten": "Netzwerk entfernt",
    "wf.airplay": "iPhones, iPads und Macs in diesem WLAN spielen über Shairport Sync, einen AirPlay-2-kompatiblen Empfänger, auf dem speaker.",
    "wf.airplayNote": "Der Lautstärkeregler am iPhone oder Mac und die Tasten am speaker stellen dieselbe Lautstärke – höchstens bis zur maximalen Lautstärke unter <a href=\"#sound\">Klang</a>. Sobald ein iPhone oder Mac spielt, pausieren Bluetooth-Handys und die Bibliothek; Hinweistöne bleiben hörbar.",
    "bt.lead": "Handys spielen ihre Musik über den speaker ab – wie über jeden Bluetooth-Lautsprecher.",
    "bt.radio": "Bluetooth-Funk",
    "bt.power": "Bluetooth ein/aus",
    "bt.addr": "Adresse",
    "bt.speaker": "Lautsprecher",
    "bt.codec": "Audiocodec",
    "bt.paired": "Gekoppelte Handys",
    "bt.pairing": "Kopplungsmodus",
    "bt.note": "Den Kopplungsmodus startest du auch mit der Aktionstaste (3 Sekunden halten). Gekoppelte Handys verbinden sich von selbst; der speaker baut nie selbst eine Verbindung auf. Der Schalter schaltet Bluetooth bis zum nächsten Start aus.",
    "bt.nearby": "Geräte in der Nähe",
    "bt.nearbyNote": "Zeigt, was der Bluetooth-Funk empfängt – so siehst du, ob er funktioniert.",
    "bt.absent": "Nicht vorhanden (Bluetooth-Treiber aus?)",
    "bt.speakerOff": "Aus (Dienst „Bluetooth-Lautsprecher“)",
    "bt.ready": "Bereit",
    "bt.stopPairing": "Kopplung beenden",
    "bt.speakerIsOff": "Der Bluetooth-Lautsprecher ist aus",
    "bt.noName": "(ohne Namen)",
    "bt.forget": "Entfernen",
    "bt.forgotten": "Entfernt: {0}",
    "bt.connected": "verbunden",
    "bt.pairedOne": "gekoppelt",
    "bt.noPhone": "Kein Handy gekoppelt",
    "bt.noneFound": "Keine Geräte gefunden",
    "bt.pairEnded": "Kopplungsmodus beendet",
    "bt.pairOn": "Kopplungsmodus an: Kopple jetzt dein Handy",
    "svc.onAfter": "Nach Neustart an",
    "svc.offAfter": "Läuft · nach Neustart aus",
    "sec.lead": "Wer den speaker erreicht und was dafür nötig ist.",
    "sec.login": "Anmeldung",
    "sec.loginNote": "Eine PIN oder ein Passwort für die ganze Weboberfläche. Abgefragt wird einmal pro Browser und erneut nach 30 Tagen oder einem Neustart des speaker. Vergessen? Starte den speaker neu und halte, sobald der Ring leuchtet, beide Lautstärketasten gedrückt, bis er dreimal grün blinkt (etwa 10 Sekunden).",
    "sec.usbOnly": "Die Anmeldung lässt sich nur über das USB-Netzwerk ändern.",
    "sec.webuiNote": "Die Verbindung ist nicht verschlüsselt (kein HTTPS). Einstellungen lassen sich nur über USB ändern, egal was hier eingestellt ist; über WLAN gibt es nur Übersicht, Lautstärke und Musik.",
    "sec.open": "Im WLAN ohne Anmeldung erreichbar: {0}",
    "listen.askYes": "Für alle öffnen",
    "webui.listen:ask": "Diese Seite für alle Netzwerke öffnen?",
    "webui.listen:askText": "Dann kann jeder in deinem WLAN diese Seite öffnen und Lautstärke und Musik bedienen. Ohne Anmeldung muss sich niemand ausweisen, und die Verbindung ist unverschlüsselt.",
    "sys.lead": "Die Software auf dem speaker, ihre Updates und der Neustart.",
    "sys.about": "Info",
    "sys.release": "Version",
    "sys.running": "Laufzeit",
    "sys.restart": "Neustart",
    "sys.restartNote": "Musik, Timer und Wecker setzen etwa eine Minute aus. Die Seite verbindet sich von selbst wieder.",
    "sys.reboot": "Neu starten",
    "sys.rebootQ": "speaker neu starten?",
    "sys.rebootText": "Musik, Timer und Wecker setzen aus, bis der speaker wieder läuft – etwa eine Minute. Die Seite verbindet sich von selbst wieder.",
    "sys.setupAgain": "Einrichtung öffnen",
    "sys.other": "Weitere Dienste und Einstellungen",
    "bk.download": "Sicherung herunterladen",
    "bk.restore": "Sicherung wiederherstellen…",
    "bk.title": "Einstellungssicherung",
    "bk.needData": "Wiederherstellen setzt voraus, dass Einstellungen und Daten getrennt vom System liegen (unter „Einstellungen und Daten“ → „Einrichten“).",
    "bk.waits": "Die zurückgespielte Sicherung ersetzt Einstellungen und Daten beim nächsten Neustart.",
    "bk.ask": "Sicherung wiederherstellen?",
    "bk.askYes": "Wiederherstellen",
    "bk.staged": "Sicherung geprüft: Sie wird beim nächsten Neustart übernommen",
    "bk.tooLarge": "Zu groß für eine Sicherung (höchstens 64 MB)",
    "dbg.lead": "Protokolle, laufende Prozesse und Hardware.",
    "dbg.log": "Protokoll",
    "dbg.procs": "Prozesse",
    "dbg.hw": "Hardware",
    "dbg.storage": "Speicher",
    "dbg.logAria": "Protokoll",
    "dbg.current": "Aktueller Start",
    "dbg.previous": "Vorheriger Start (pstore)",
    "dbg.filter": "Filtern",
    "dbg.follow": "Live mitlesen",
    "dbg.storageTitle": "Speicher, Einhängepunkte und Module",
    "dbg.noPrevious": "Kein Protokoll vom vorherigen Start: pstore hebt es nur über einen Warmstart hinweg auf.",
    "fb.lead": "Ein Blick in das Dateisystem des speaker.",
    "fb.note": "Nur Lesezugriff. Gerätedateien, der Kernel-Nachrichtenstrom, Prozessspeicher und debugfs sind ausgenommen.",
    "fb.downloadName": "{0} herunterladen",
    "fb.empty": "Leer",
    "fb.first": "{0}  (erste 256 KB)",
    "fb.binary": "Binärdatei: bitte herunterladen.",
    "fb.emptyFile": "(leer)",
    "wz.setup": "Einrichtung",
    "wz.later": "Später",
    "wz.welcome": "Willkommen",
    "wz.steps": "In wenigen Schritten ist der speaker startklar:",
    "wz.stepAuth": "<b>Anmeldung</b>: eine PIN oder ein Passwort für diese Weboberfläche",
    "wz.stepWifi": "<b>WLAN</b>: das Netzwerk, mit dem sich der speaker verbindet",
    "wz.stepName": "<b>Gerätename</b>: so sehen Handys, iPhones und Macs den speaker",
    "wz.skipNote": "Du kannst jeden Schritt überspringen und später nachholen; die Einrichtung lässt sich unter System erneut starten.",
    "wz.auth": "Weboberfläche schützen",
    "wz.authText": "Über diese Weboberfläche steuerst du den ganzen speaker: Musik, Lautstärke, WLAN, Dienste, Dateien. Eine PIN oder ein Passwort hält alle anderen in deinem Netzwerk draußen. Abgefragt wird einmal pro Browser und erneut nach 30 Tagen oder einem Neustart des speaker.",
    "wz.authNote": "Die Verbindung ist nicht verschlüsselt (kein HTTPS): Wer im Netzwerk mithört, kann PIN oder Passwort mitlesen. Nutze die Weboberfläche deshalb nur in deinem eigenen Netzwerk und mach sie nie aus dem Internet erreichbar. Vergessen? Starte den speaker neu und halte, sobald der Ring leuchtet, beide Lautstärketasten gedrückt, bis er dreimal grün blinkt (etwa 10 Sekunden).",
    "wz.imageText": "Das Originalsystem liegt noch unverändert auf dem speaker. Lade eine vollständige Kopie herunter und bewahre sie sicher auf: Sobald sein Platz anders genutzt wird, ist diese Datei der einzige Weg zurück zum Originalsystem.",
    "wz.imagePrivate": "Das Image ist privat: Es enthält Software, die nur für dieses eine Gerät lizenziert ist, und gerätespezifische Daten. Gib es nie weiter und veröffentliche es nicht.",
    "wz.imageNote": "Auf dem speaker ändert sich nichts. Der Download ist komprimiert, braucht einige Minuten und zeigt keine Gesamtgröße an – warte, bis der Browser ihn als abgeschlossen meldet.",
    "wz.dataNote": "„Weiter“ fragt dann noch einmal nach, bevor etwas gelöscht wird. Deine Einstellungen und Daten ziehen mit dem Neustart am Ende der Einrichtung dorthin um.",
    "wz.dataReady": "Deine Einstellungen und Daten liegen schon getrennt vom System.",
    "wz.dataPending": "Eingerichtet: Deine Einstellungen und Daten ziehen beim nächsten Neustart dorthin um.",
    "wz.wifiWarn": "Die WLAN-Firmware fehlt: WLAN startet erst, wenn die Fire-OS-Dateien wiederhergestellt sind und der speaker neu gestartet wurde.",
    "wz.wifiNote": "WPA2-Personal. Der speaker speichert das Netzwerk und verbindet sich bei jedem Start damit. Ohne WLAN ist er nur über USB erreichbar, und die Uhrzeit wird nicht gestellt.",
    "wz.name": "Gerätename",
    "wz.nameText": "Unter diesem Namen sehen Handys, iPhones und Macs den speaker – bei Bluetooth und AirPlay gleichermaßen.",
    "wz.nameNote": "Bis zu 48 Zeichen. Ein neuer Name gilt nach einem Neustart.",
    "dev.name": "Name",
    "dev.name:help": "Unter diesem Namen sehen Handys, iPhones und Macs den speaker – bei Bluetooth und AirPlay gleichermaßen.",
    "dev.nameBoth": "Ein Name für beide",
    "dev.both": "Bluetooth zeigt „{0}“, AirPlay „{1}“. Ein Name, den du hier speicherst, gilt für beide.",
    "wz.voiceNeeds": "Der Assistent braucht außerdem die Dienste „Sprachassistent“ und „Mikrofone“ unter Sprachsteuerung; sie starten nach einem Neustart.",
    "wz.saveNext": "Speichern und weiter",
    "wz.whyImage": "Download bestätigen oder überspringen.",
    "wz.whyData": "Haken setzen oder überspringen.",
    "wz.whyWifi": "Erst mit einem Netzwerk verbinden oder überspringen.",
    "wz.whyName": "Namen eingeben oder überspringen.",
    "wz.sumKeyNone": "keiner: Der Assistent erledigt, was er selbst kann",
    "wz.allSet": "Alles eingerichtet",
    "wz.later2": "Alles hier kannst du später im passenden Bereich des Menüs ändern.",
    "wz.back": "Zurück",
    "wz.skip": "Überspringen",
    "wz.next": "Weiter",
    "wz.finish": "Abschließen",
    "wz.done": "Fertig",
    "wz.step": "Schritt {0} von {1} · {2}",
    "wz.found": "Gefunden",
    "wz.notFound": "Nicht gefunden",
    "wz.missWifi": "ohne WLAN-Firmware gibt es weder WLAN noch Bluetooth",
    "wz.missJoin": ", und ",
    "wz.missing": "Stell eine Sicherung wieder her oder überspring den Schritt. Bedenke: {0}.",
    "wz.notSaved": "Nicht gespeichert",
    "wz.wifiNow": "Verbunden mit {0}.",
    "wz.wifiSaved": "Gespeichertes Netzwerk: {0}. (Noch) nicht verbunden.",
    "wz.wifiNone": "Noch kein Netzwerk eingerichtet. Suche dein Netzwerk und wähle es aus.",
    "wz.sumFiles": "WLAN-Firmware und Klangabstimmung vorhanden",
    "wz.sumFilesNo": "unvollständig: Stell unter „Sicherung und Speicher“ eine Sicherung wieder her",
    "wz.sumImage": "Download bestätigt",
    "wz.sumImageNot": "noch nicht heruntergeladen",
    "wz.sumDataReady": "getrennt vom System",
    "wz.sumDataPending": "eingerichtet: Sie ziehen beim Neustart um",
    "wz.sumDataUnused": "nicht eingerichtet: Updates setzen das voraus",
    "wz.sumDataNone": "kein eigener Platz: Sie bleiben im System-Slot",
    "wz.sumLogin": "{0}, mit {1}",
    "wz.sumLoginNone": "keine: Die Weboberfläche ist offen",
    "wz.protected": "Geschützt",
    "wz.open": "Offen",
    "wz.sumWifiNone": "kein Netzwerk eingerichtet",
    "wz.skipped": "Übersprungen",
    "wz.set": "Festgelegt",
    "wz.noKey": "Kein Schlüssel",
    "scope.off": "Aus",
    "scope.wifi": "Nur WLAN",
    "scope.all": "WLAN und USB",
    "kind.pin": "PIN",
    "kind.password": "Passwort",
    "login.cred": "PIN oder Passwort",
    "login.go": "Anmelden",
    "login.note": "Vergessen? Starte den speaker neu und halte, sobald der Ring leuchtet, beide Lautstärketasten gedrückt, bis er dreimal grün blinkt (etwa 10 Sekunden). Damit wird die Anmeldung entfernt.",
    "login.pin": "PIN",
    "login.password": "Passwort",
    "login.retry": "{0} – nächster Versuch in {1}",
    "auth.ask": "Anmeldung verlangen",
    "auth.all": "Über WLAN und USB (empfohlen)",
    "auth.wifi": "Nur über WLAN (USB bleibt offen)",
    "auth.off": "Nie: keine Anmeldung",
    "auth.warnOff": "Ohne Anmeldung kann jeder die Weboberfläche nutzen, der sie erreicht: im USB-Netzwerk alles, im WLAN (wenn sie aus allen Netzwerken erreichbar ist) Übersicht, Lautstärke und Musik.",
    "auth.with": "Art der Anmeldung",
    "auth.kindPin": "PIN: nur Ziffern, mindestens 6",
    "auth.kindPassword": "Passwort: mindestens 10 Zeichen",
    "auth.warnPin": "Die Weboberfläche ist aus dem WLAN erreichbar. Ein Programm, das es immer wieder versucht, errät eine PIN schnell – trotz der Wartezeiten, die der speaker erzwingt. Nimm lieber ein Passwort.",
    "auth.again": "Wiederholung",
    "auth.pin": "PIN",
    "auth.password": "Passwort",
    "auth.newPin": "Neue PIN",
    "auth.newPassword": "Neues Passwort",
    "auth.unchanged": "unverändert",
    "auth.curPin": "Aktuelle PIN",
    "auth.curPassword": "Aktuelles Passwort",
    "auth.pinRule": "Eine PIN besteht nur aus Ziffern, mindestens 6.",
    "auth.passwordRule": "Ein Passwort braucht mindestens 10 Zeichen: Buchstaben, Ziffern und Sonderzeichen, keine Umlaute.",
    "auth.differ": "Die beiden Eingaben stimmen nicht überein.",
    "auth.needPin": "Gib eine PIN ein.",
    "auth.needPassword": "Gib ein Passwort ein.",
    "auth.needAgain": "Wiederhole die Eingabe.",
    "auth.needCurPin": "Gib zuerst die aktuelle PIN ein.",
    "auth.needCurPassword": "Gib zuerst das aktuelle Passwort ein.",
    "auth.nothing": "Es gibt keine Änderung zum Speichern.",
    "pw.show": "Eingabe anzeigen",
    "cfg.help": "Erklärung",
    "cfg.afterReboot": "nach Neustart",
    "cfg.default": "Standard",
    "cfg.reset": "Auf Standard zurücksetzen",
    "cfg.setReplace": "gesetzt (zum Ersetzen eingeben)",
    "cfg.unset": "nicht gesetzt",
    "cfg.other": "Andere…",
    "cfg.tzAria": "Zeitzone als POSIX-TZ-Regel",
    "feature.voice": "Mikrofone",
    "feature.voice:help": "Hören in die Richtung, aus der jemand spricht, und achten auf das Weckwort.",
    "feature.volume": "Systemlautstärke",
    "feature.volume:help": "Eine Lautstärke für den Lautsprecher, gesteuert über die Tasten, Handys und diese Seite. Aus: Der Lautsprecher bleibt auf dem Pegel, mit dem der Treiber startet.",
    "feature.dsp": "Klangabstimmung",
    "feature.dsp:help": "Aus: Der Lautsprecher spielt ohne Abstimmung, und die Klangregelung wirkt nicht.",
    "feature.aux": "AUX-Eingang",
    "feature.aux:help": "Der Lautsprecher gibt wieder, was an der 3,5-mm-Buchse ankommt. Den Pegel bestimmt die Lautstärke am Handy oder Fernseher, die Lautstärke des speaker wirkt zusätzlich.",
    "aux.mode": "Modus",
    "aux.mode=off": "Aus",
    "aux.mode=auto": "Automatisch",
    "aux.mode=tv": "TV",
    "aux.mode:help": "Automatisch: spielt, sobald Musik an der Buchse ankommt, und stoppt nach 10 Sekunden Stille. TV: gibt den Eingang dauerhaft und mit der geringsten Verzögerung wieder, damit der Ton zum Bild passt.",
    "speaker.channel": "Kanal",
    "speaker.channel=stereo": "Stereo",
    "speaker.channel=left": "Links",
    "speaker.channel=right": "Rechts",
    "speaker.channel:help": "Stereo mischt beide Kanäle; Links oder Rechts gibt nur diesen Kanal wieder – für zwei Echos als Stereopaar. Gilt für jede Quelle.",
    "speaker.output": "Ausgabe",
    "speaker.output=speaker": "Lautsprecher",
    "speaker.output=jack": "3,5-mm-Buchse",
    "speaker.output:help": "Mit der 3,5-mm-Buchse als Ausgabe ist der Lautsprecher stumm und der AUX-Eingang aus.",
    "feature.ring": "Lichtring",
    "feature.ring:help": "Rot bei stummgeschalteten Mikrofonen, dazu Lautstärkeänderungen und der Bluetooth-Kopplungsmodus.",
    "feature.bootanim": "Startanimation",
    "feature.bootanim:help": "Der Ring dreht sich, während der speaker startet.",
    "feature.visualizer": "Klanganzeige",
    "feature.visualizer:help": "Die anderen Anzeigen des Rings haben Vorrang.",
    "feature.wifi": "WLAN",
    "feature.bluetooth": "Bluetooth-Lautsprecher",
    "feature.airplay": "AirPlay-Empfänger",
    "feature.airplay:help": "iPhones, iPads und Macs im WLAN spielen auf dem speaker. Braucht WLAN.",
    "feature.assistant": "Sprachassistent",
    "feature.webui": "Weboberfläche",
    "feature.webui:help": "Diese Seite und ihre API, auf Port 80.",
    "feature.webui:ask": "Weboberfläche ausschalten?",
    "feature.webui:askYes": "Ausschalten",
    "volume.initial": "Lautstärke nach dem Start",
    "volume.initial:help": "In Prozent des Bereichs bis zur maximalen Lautstärke.",
    "volume.max_attenuation": "Maximale Lautstärke",
    "volume.max_attenuation:full": "Voll",
    "volume.max_attenuation:help": "Wie laut der Lautsprecher bei voller Lautstärke wird. „Voll“ ist das Lauteste, was er schafft.",
    "volume.sound": "Signalton der Lautstärketasten",
    "volume.sound:help": "Ein kurzer Ton in der neuen Lautstärke, wenn du sie mit den Tasten änderst.",
    "volume.keepalive": "Knacken vermeiden (leises Rauschen)",
    "volume.keepalive:help": "An: Töne starten sofort und ohne Knacken, dazwischen ein leises Rauschen. Aus: Stille zwischen den Tönen, dafür ein Knacken, wenn einer beginnt.",
    "volume.ring": "Lautstärkeänderungen anzeigen",
    "volume.ring:help": "Ein Bogen auf dem Ring, sobald sich die Lautstärke ändert.",
    "dsp.bass": "Bass",
    "dsp.bass:help": "Unter 120 Hz.",
    "dsp.mid": "Mitten",
    "dsp.mid:help": "Um 800 Hz.",
    "dsp.treble": "Höhen",
    "dsp.treble:help": "Über 6 kHz.",
    "dsp.boost": "Lautstärkeanhebung",
    "dsp.boost:help": "Lauter bei gleicher Lautstärke; der Limiter der Klangabstimmung fängt die Spitzen weiterhin ab.",
    "ring.auto_brightness": "Im Dunkeln dimmen",
    "ring.auto_brightness:help": "Der Ring richtet sich nach dem Lichtsensor. Aus: immer volle Helligkeit.",
    "ring.min_brightness": "Helligkeit im Dunkeln",
    "ring.min_brightness:help": "Wie weit der Ring abdunkelt, in Prozent der vollen Helligkeit.",
    "visualizer.style": "Darstellung",
    "visualizer.style=level": "Pegel",
    "visualizer.style=spectrum": "Spektrum",
    "visualizer.style:help": "Pegel: ein Bogen, der mit der Musik wächst, von Grün bis Rot. Spektrum: sieben Bänder von Bass bis Höhen, von Rot bis Violett.",
    "wifi.country": "Land",
    "wifi.country:placeholder": "z. B. DE",
    "wifi.country:help": "Die zwei Buchstaben deines Landes (ISO 3166, etwa DE, AT oder CH), für die dort erlaubten Kanäle und Sendeleistungen.",
    "bluetooth.name": "Name",
    "bluetooth.name:help": "Unter diesem Namen sehen Handys den speaker.",
    "bluetooth.pair_seconds": "Kopplungsdauer",
    "bluetooth.pair_seconds:help": "So lange bleibt der speaker im Kopplungsmodus sichtbar.",
    "bluetooth.sound": "Signaltöne",
    "bluetooth.sound:help": "Leise Töne im Kopplungsmodus und ein Signalton, wenn sich ein Handy koppelt oder verbindet.",
    "airplay.name": "Name",
    "airplay.name:help": "Unter diesem Namen sehen iPhones und Macs den speaker. Ein %-Zeichen wird weggelassen.",
    "webui.listen": "Erreichbar über",
    "webui.listen=usb": "Nur USB",
    "webui.listen=any": "Alle Netzwerke",
    "webui.listen:help": "Nur USB: nur der Computer am Kabel. Alle Netzwerke: auch alle im WLAN – richte dann eine Anmeldung ein, am besten mit Passwort.",
    "webui.storage_mb": "Speicher für die Musikbibliothek",
    "webui.storage_mb:help": "Etwa 11 Minuten Musik pro 128 MB. Die Bibliothek liegt im Arbeitsspeicher und ist nach einem Neustart leer.",
    "tz.utc": "UTC",
    "tz.london": "London, Dublin, Lissabon",
    "tz.berlin": "Berlin, Wien, Zürich, Paris, Rom",
    "tz.helsinki": "Helsinki, Athen, Kiew",
    "tz.istanbul": "Istanbul, Moskau, Riad",
    "tz.dubai": "Dubai",
    "tz.india": "Indien",
    "tz.bangkok": "Bangkok, Jakarta",
    "tz.beijing": "Peking, Singapur, Perth",
    "tz.tokyo": "Tokio, Seoul",
    "tz.sydney": "Sydney, Melbourne",
    "tz.auckland": "Auckland",
    "tz.saopaulo": "São Paulo, Buenos Aires",
    "tz.newyork": "New York, Toronto",
    "tz.chicago": "Chicago",
    "tz.denver": "Denver",
    "tz.phoenix": "Phoenix",
    "tz.la": "Los Angeles, Vancouver",
    "tz.anchorage": "Anchorage",
    "tz.honolulu": "Honolulu"
  }
};
let lang = document.documentElement.lang === 'de' ? 'de' : 'en';   /* chosen before the first paint */

function has(key) { return key in STRINGS[lang] || key in STRINGS.en; }

/* The text of key in the current language, {0}, {1}, ... filled from args. */
function t(key, args) {
  const s = STRINGS[lang][key] ?? STRINGS.en[key] ?? key;
  return args == null ? s : s.replace(/\{(\d)\}/g, (m, i) => args[i] ?? m);
}

/* The page's name for a value the device reports, else the value as it is. */
function tv(key, value) { return has(key) ? t(key) : value; }

const apiText = msg => msg;

const I18N_ATTRS = [['data-i18n-aria', 'aria-label'], ['data-i18n-title', 'title'], ['data-i18n-ph', 'placeholder']];

/* The markup in the current language, the login form's template included. */
function translatePage() {
  document.documentElement.lang = lang;
  for (const root of [document, $('auth-fields').content]) {
    for (const e of root.querySelectorAll('[data-i18n]')) {
      const k = e.dataset.i18n;
      if (!(k in STRINGS.en)) STRINGS.en[k] = e.innerHTML;
      e.innerHTML = t(k);
    }
    for (const [a, attr] of I18N_ATTRS) {
      for (const e of root.querySelectorAll('[' + a + ']')) {
        const k = e.getAttribute(a);
        if (!(k in STRINGS.en)) STRINGS.en[k] = e.getAttribute(attr);
        e.setAttribute(attr, t(k));
      }
    }
  }
  for (const b of document.querySelectorAll('.langsw button')) b.setAttribute('aria-checked', String(b.dataset.lang === lang));
  for (const g of document.querySelectorAll('.langsw')) rove(g);
}

/* A number with d decimals, with a decimal comma in German. */
function fix(n, d) {
  const s = n.toFixed(d);
  return lang === 'de' ? s.replace('.', ',') : s;
}

/* "YYYY-MM-DD hh:mm[:ss]" as the language writes a date. */
function fmtStamp(iso) {
  if (lang !== 'de') return iso;
  const [day, time] = iso.split(' ');
  return day.split('-').reverse().join('.') + ' ' + time;
}

function fmtBytes(n) {
  if (n == null) return DASH;
  const units = ['B', 'KB', 'MB', 'GB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return fix(n, i && n < 100 ? 1 : 0) + ' ' + units[i];
}

function fmtTime(s) {
  s = Math.max(0, Math.floor(s || 0));
  const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60), sec = String(s % 60).padStart(2, '0');
  return h ? h + ':' + String(m).padStart(2, '0') + ':' + sec : m + ':' + sec;
}

function fmtUptime(s) {
  if (s == null) return DASH;
  const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
  if (d) return t(d === 1 ? 'dur.day' : 'dur.days', [d, h]);
  if (h) return t('dur.hm', [h, m]);
  return t('dur.ms', [m, Math.floor(s % 60)]);
}

/* ---------- API ---------- */



class ApiError extends Error {}

let api;
const OCTET = (body) => ({ type: 'application/octet-stream', body });

/* The banner for a failed poll ('error': the device's message; 'offline': no answer; '': all well), and the state
   under the device name. Without an answer the views fade and take no input until the device is back; after a
   restart asked for here that is expected, and a neutral line says so instead of an error. */
let restarting = 0;             /* setTimeout of a restart asked for here, until the device is back from it */

function showBanner(kind, text) {
  const down = kind === 'offline', calm = down && !!restarting;
  $('banner').hidden = !kind;
  $('banner').classList.toggle('info', calm);
  $('banner').textContent = !kind ? '' : down ? t(calm ? 'com.restarting' : 'com.retrying') : text;
  $('conn').dataset.state = !kind ? 'ok' : calm ? 'wait' : 'bad';
  $('conn').textContent = t(!kind ? 'com.online' : calm ? 'com.rebooting' : down ? 'com.offline' : 'com.error');
  document.body.classList.toggle('offline', down);
  for (const s of document.querySelectorAll('main > section')) s.inert = down;
}

/* What an action came to: a success for 4 s, a failure (announced as an alert) until closed or ERROR_MS. */
const ERROR_MS = 10000;
let toastTimer;
function toast(text, ok) {
  const box = $('toast');
  clearTimeout(toastTimer);
  box.hidden = true;
  box.setAttribute('role', ok ? 'status' : 'alert');
  box.classList.toggle('ok', !!ok);
  setText('toast-text', text);
  box.hidden = false;
  toastTimer = setTimeout(() => { box.hidden = true; }, ok ? 4000 : ERROR_MS);
}

$('toast-close').addEventListener('click', () => {
  clearTimeout(toastTimer);
  $('toast').hidden = true;
});

/* An error for the user: the device's message in the page's language where known. */
function describe(err) {
  return err instanceof ApiError ? apiText(err.message) : t('com.unreachable');
}

/* Poll helper: fetch, reflect network/API failures in the banner, then render.
   A render bug is ours, not the device's: it goes to the console and leaves the banner alone. */
async function poll(query, render) {
  let data;
  try {
    data = await api(query);
    showBanner('');
  } catch (err) {
    if (err instanceof ApiError) showBanner('error', t('com.deviceError', [apiText(err.message)]));
    else showBanner('offline');
    return;
  }
  try {
    render(data);
  } catch (err) {
    console.error(err);
  }
}

/* User-triggered command: failures show as a toast. Returns true on success. */
async function command(query, post = true, timeoutMs) {
  try {
    await api(query, post, timeoutMs);
    return true;
  } catch (err) {
    toast(describe(err));
    return false;
  }
}

/* Run fn every `ms` while active() holds, never overlapping itself. */
function every(ms, active, fn) {
  const tick = async () => {
    if (!loginShown && active()) await fn();
    setTimeout(tick, ms);
  };
  tick();
}

/* A button that asks for a second click within 3 s instead of a modal dialog; ask: the key of the question.
   The question and the label share the button's place (.twice), so it keeps its width; a second click in the
   first ARM_MS (a double click, a double tap) is not taken as the answer. */
const ARM_MS = 400;

function confirmClick(btn, ask, action) {
  const a = el('span', 'twice-a'), q = el('span', 'twice-b', t(ask)), both = el('span', 'twice');
  a.append(...btn.childNodes);
  q.dataset.i18n = ask;
  both.append(a, q);
  btn.replaceChildren(both);
  let armed = null, since = 0, label = null;
  const disarm = () => {
    clearTimeout(armed);
    armed = null;
    btn.classList.remove('armed');
    if (label != null) btn.setAttribute('aria-label', label);
  };
  btn.addEventListener('click', async () => {
    if (!armed) {
      btn.classList.add('armed');
      since = performance.now();
      label = btn.getAttribute('aria-label');
      if (label != null) btn.setAttribute('aria-label', t(ask));
      armed = setTimeout(disarm, 3000);
      return;
    }
    if (performance.now() - since < ARM_MS) return;
    disarm();
    btn.disabled = true;
    try { await action(); } finally { btn.disabled = false; }
  });
}

function kvRows(id, rows) {
  const nodes = [];
  for (const [k, v] of rows) nodes.push(el('dt', '', k), el('dd', '', v));
  $(id).replaceChildren(...nodes);
}

/* A question in a dialog, for the few changes that deserve one. Resolves to true for the button `yes`, which
   is red with `danger`: for what cannot be undone. */
function ask(title, text, yes, danger) {
  const d = $('ask');
  setText('ask-title', title);
  setText('ask-text', text);
  setText('ask-yes', yes);
  $('ask-yes').classList.toggle('bad', !!danger);
  return new Promise((resolve) => {
    d.returnValue = '';
    d.addEventListener('close', () => resolve(d.returnValue === 'yes'), { once: true });
    d.showModal();
  });
}

$('ask-yes').addEventListener('click', () => $('ask').close('yes'));
$('ask-no').addEventListener('click', () => $('ask').close(''));

/* ---------- theme ---------- */

const THEMES = ['auto', 'light', 'dark'];
const systemDark = matchMedia('(prefers-color-scheme: dark)');
let theme = 'auto';

function applyTheme() {
  const dark = theme === 'dark' || (theme === 'auto' && systemDark.matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
  const name = t('theme.' + theme);
  setText('theme-label', t('theme', [name]));
  $('theme').title = t('theme', [name]);
  $('theme').setAttribute('aria-label', t('theme.change', [name]));
}

function initTheme() {
  try { theme = localStorage.getItem('theme') || 'dark'; } catch (e) { /* private mode */ }
  if (!THEMES.includes(theme)) theme = 'auto';
  $('theme').addEventListener('click', () => {
    theme = THEMES[(THEMES.indexOf(theme) + 1) % THEMES.length];
    try { localStorage.setItem('theme', theme); } catch (e) { /* private mode */ }
    applyTheme();
  });
  systemDark.addEventListener('change', applyTheme);
  applyTheme();
}

/* ---------- views: the categories of the menu ---------- */

const VIEWS = ['overview', 'music', 'sound', 'voice', 'ring', 'wifi', 'bluetooth', 'home', 'security', 'system',
  'storage', 'debug', 'files', 'setup'];                         /* setup: not in the menu */
const NET_VIEWS = ['overview', 'wifi', 'bluetooth', 'home'];      /* follow ?network */
const CONF_VIEWS = ['music', 'sound', 'voice', 'ring', 'wifi', 'bluetooth', 'home', 'security', 'system', 'storage'];   /* services and settings */
/* over Wi-Fi: views that show part of what they have (a line says how to get the rest), and views with nothing
   to show there (one card says it, and their menu entry has a lock) */
const ADMIN_VIEWS = ['sound', 'voice', 'ring', 'wifi', 'bluetooth', 'home', 'system', 'debug'];
const LOCKED_VIEWS = ['security', 'storage', 'files'];
let view = 'overview';

function guest() { return !!auth && !auth.admin; }

function showView(name) {
  view = VIEWS.includes(name) ? name : 'overview';
  const locked = guest() && LOCKED_VIEWS.includes(view);
  for (const v of VIEWS) $('view-' + v).hidden = v !== view || locked;
  $('view-guest').hidden = !locked;
  if (locked) {
    const head = $('view-' + view).querySelector('.vh');
    setText('guest-eyebrow', head.querySelector('.eyebrow').textContent);
    setText('guest-title', head.querySelector('h2').textContent);
  }
  document.body.classList.toggle('setup', view === 'setup');
  for (const a of document.querySelectorAll('nav a')) {
    if (a.dataset.view === view) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
  /* on a phone, More stands for every category without a shortcut */
  if (document.querySelector('#tabs a[data-view="' + view + '"]')) $('menu-open').removeAttribute('aria-current');
  else $('menu-open').setAttribute('aria-current', 'page');
  closeMenu();
  $('guest').hidden = !guest() || !ADMIN_VIEWS.includes(view);
  scrollTo(0, 0);
  if (locked) return;
  refreshPending();
  if (view === 'music') { refreshPlayer(); refreshSongs(); }
  if (NET_VIEWS.includes(view)) refreshNetwork();
  if (CONF_VIEWS.includes(view)) refreshConfig();
  if (view === 'overview') refreshOverview();
  if (view === 'voice') showVoice();
  if (view === 'security') refreshAuth();
  $('upd-card').hidden = !isAdmin();
  if (view === 'system' && isAdmin()) refreshFirmware();
  if (view === 'setup') openSetup();
  if (view === 'debug') {
    $('debug-tabs').hidden = !isAdmin();
    showDebugTab(isAdmin() ? debugTab : 'hw');
    if (isAdmin()) {
      $('log').dataset.shown = '';              /* a hidden pane loses its scroll position */
      refreshLog();
      refreshText('procs', 'procs');
      refreshText('system', 'sysinfo');
    }
  }
  if (view === 'files' && !$('fb-list').children.length) listDir(fbPath);
}

/* Over Wi-Fi: what needs the USB network is disabled and says so; the menu entries of views with nothing to
   show there carry a lock. Again after a change of language, for the tooltips. */
function applyAdmin() {
  const why = t('com.usbOnlyHint');
  for (const e of document.querySelectorAll('[data-admin]')) {
    if (isAdmin()) {
      /* undo only what this function locked (the first answer may have failed) */
      if (!('locked' in e.dataset)) continue;
      delete e.dataset.locked;
      if (e.tagName === 'A') { e.removeAttribute('aria-disabled'); e.removeAttribute('tabindex'); } else e.disabled = false;
      e.removeAttribute('title');
      continue;
    }
    if (e.tagName === 'A') {
      e.setAttribute('aria-disabled', 'true'); e.tabIndex = -1; e.dataset.locked = '';
    } else if (!e.disabled || 'locked' in e.dataset) {
      e.disabled = true; e.dataset.locked = '';
    }
    e.title = why;
  }
  for (const a of document.querySelectorAll('#nav a')) {
    const lock = LOCKED_VIEWS.includes(a.dataset.view) && guest();
    if (lock && !a.querySelector('.lock')) {
      const l = icon('lock');
      l.classList.add('lock');
      a.append(l);
    }
    if (lock) a.title = why;
  }
}

/* disabled, or disabled anyway over Wi-Fi */
function adminOnly(e, disabled) { e.disabled = disabled || !isAdmin(); }

/* A group of a few (.seg: values, tabs, the language) is one Tab stop; the arrow keys move within it and choose. */
function rove(group) {
  const items = [...group.children].filter((b) => !b.hidden);
  const on = items.find((b) => b.getAttribute('aria-checked') === 'true' || b.getAttribute('aria-selected') === 'true') || items[0];
  for (const b of items) b.tabIndex = b === on ? 0 : -1;
}

const ROVE_KEYS = { ArrowLeft: -1, ArrowUp: -1, ArrowRight: 1, ArrowDown: 1 };
addEventListener('keydown', (e) => {
  const group = e.target instanceof Element && e.target.parentElement && e.target.parentElement.closest('.seg');
  if (!group || !(e.key in ROVE_KEYS || e.key === 'Home' || e.key === 'End')) return;
  const items = [...group.children].filter((b) => !b.hidden && !b.disabled);
  const i = items.indexOf(e.target);
  if (i < 0) return;
  e.preventDefault();
  const n = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : (i + ROVE_KEYS[e.key] + items.length) % items.length;
  items[n].focus();
  items[n].click();
});

/* The menu as a drawer (phones): opened by More, closed by a choice, the cross, a tap beside it or Escape. */
function openMenu() {
  document.body.classList.add('menu');
  $('menu-open').setAttribute('aria-expanded', 'true');
  document.querySelector('main').inert = true;
  $('menu-close').focus();
}

function closeMenu() {
  const back = document.body.classList.contains('menu') && $('nav').contains(document.activeElement);
  document.body.classList.remove('menu');
  $('menu-open').setAttribute('aria-expanded', 'false');
  document.querySelector('main').inert = false;
  if (back) $('menu-open').focus();
}

function initViews() {
  $('menu-open').addEventListener('click', openMenu);
  $('menu-close').addEventListener('click', closeMenu);
  $('scrim').addEventListener('click', closeMenu);
  addEventListener('keydown', (e) => { if (e.key === 'Escape') closeMenu(); });
  for (const a of document.querySelectorAll('#nav a')) a.addEventListener('click', closeMenu);   /* also the current one */
  addEventListener('hashchange', () => showView(location.hash.slice(1)));
  /* past the menu: to the view, without changing the hash (which names the view) */
  $('skip').addEventListener('click', (e) => {
    e.preventDefault();
    $('main').focus();
  });
  $('setup-again').addEventListener('click', () => { location.hash = 'setup'; });
  applyAdmin();
  initBalance();
  showView(location.hash.slice(1));
}

/* Two columns of cards end level, so no hole opens above a full-width card under them (.cols holding a .wide
   card) and no column runs on alone: the cards are shared between the columns so that their heights differ
   least, for what the cards hold at the moment (Updates, Settings and data, a scanned list grow and shrink a
   lot). A card never splits, and none moves while the columns are within BALANCE_SLACK of level; each column
   keeps the reading order of the markup (row by row, left before right), and the first card stays at the top
   left. Where the columns are one (narrower than the media query of .cols), the markup's order stands. */
const BALANCE_SLACK = 40;
const MOVE_COST = 10;           /* px of difference a card in its own column is worth: ties stay put */
const twoCols = matchMedia('(min-width: 1160px)');

function initBalance() {
  for (const cols of document.querySelectorAll('.cols')) {
    if (!cols.querySelector(':scope > .col')) continue;
    const columns = [...cols.querySelectorAll(':scope > .col')];
    const cards = [];
    columns.forEach((col, c) => [...col.children].forEach((card, i) => cards.push({ card, home: c, side: c, rank: i * 2 + c })));
    const set = { columns, cards };
    let queued = false;
    const later = () => {
      if (queued) return;
      queued = true;
      requestAnimationFrame(() => { queued = false; balance(set); });
    };
    const watch = new ResizeObserver(later);
    for (const x of cards) watch.observe(x.card);
    twoCols.addEventListener('change', later);
  }
}

function balance({ columns, cards }) {
  let sides = cards.map((x) => x.home);
  if (twoCols.matches) {
    const gap = parseFloat(getComputedStyle(columns[0]).rowGap) || 0;
    const h = cards.map((x) => x.card.offsetHeight);        /* 0: hidden, takes no room */
    const diff = (s) => {
      const sum = [0, 0];
      h.forEach((v, i) => { if (v) sum[s[i]] += v + gap; });
      return Math.abs(sum[0] - sum[1]);
    };
    sides = cards.map((x) => x.side);
    if (diff(sides) > BALANCE_SLACK) {
      let best = Infinity;
      for (let m = 0; m < 1 << cards.length; m += 2) {      /* even: the first card stays left */
        const s = cards.map((x, i) => m >> i & 1);
        const cost = diff(s) + MOVE_COST * s.filter((v, i) => h[i] && v !== cards[i].home).length;
        if (cost < best) { best = cost; sides = s; }
      }
    }
  }
  if (sides.every((v, i) => v === cards[i].side)) return;
  /* a card someone types in stays where it is: moving it would drop the focus */
  if (cards.some((x, i) => sides[i] !== x.side && x.card.contains(document.activeElement))) return;
  /* only the cards out of place move: one that keeps its place keeps its focus */
  columns.forEach((col, c) => {
    let at = col.firstElementChild;
    for (const x of cards.filter((y, i) => sides[i] === c).sort((p, q) => p.rank - q.rank)) {
      if (x.card === at) at = at.nextElementSibling;
      else col.insertBefore(x.card, at);
    }
  });
  cards.forEach((x, i) => { x.side = sides[i]; });
}

/* ---------- overview ---------- */

const HISTORY = 300;            /* samples per sparkline: 10 min at one per 2 s */
const tempRows = new Map();     /* sensor name -> { val, line, history } */
let prevStats = null;
let statsAt = 0;               /* performance.now() when prevStats came in */

/* The device's seconds since boot right now, from the last statistics; null before the first. */
function deviceUptime() {
  return prevStats && prevStats.uptime != null ? prevStats.uptime + (performance.now() - statsAt) / 1000 : null;
}

function shortModel(m) { return m || DASH; }

function renderSystem(s) {
  setText('model', shortModel(s.model));
  $('model').title = s.model || '';
  setText('sys-model', s.model);
  document.title = shortModel(s.model);
  for (const id of ['brand-ver', 'side-ver']) setText(id, s.version || DASH);
  setText('kernel', s.kernel);
  setText('release', s.release || DASH);
  setText('uptime', fmtUptime(s.uptime));
  setText('sys-uptime', fmtUptime(s.uptime));

  setText('load', s.load.map((v) => v == null ? DASH : fix(v, 2)).join('  '));
  setText('clock', s.time == null ? DASH : fmtStamp(new Date(s.time * 1000).toISOString().replace('T', ' ').slice(0, 19)));
}

/* Busy share between two cumulative /proc/stat samples; idle and iowait count as idle. */
function cpuUsage(prev, cur) {
  if (prev.includes(null) || cur.includes(null)) return null;
  const sum = (a) => a.reduce((x, y) => x + y, 0);
  const total = sum(cur) - sum(prev);
  const idle = (cur[3] + cur[4]) - (prev[3] + prev[4]);
  return total > 0 ? (total - idle) / total : null;
}

function renderCpu(cpu, prev) {
  const usage = prev ? cpuUsage(prev.cpu.jiffies, cpu.jiffies) : null;
  if (usage != null) {
    setText('cpu-pct', (usage * 100).toFixed(0) + ' %');
    setBar('cpu-bar', usage);
  }
  setText('cpu-freq', cpu.freq_khz.map((k) => k == null ? DASH : Math.round(k / 1000)).join(' / '));
  setText('cpu-max', cpu.max_khz == null ? DASH : Math.round(cpu.max_khz / 1000) + ' MHz');
  setText('cpu-gov', cpu.governor);
}

/* Speech output renders its phrases once after a language is installed: that explains a busy CPU. */
function renderTtsNote(tts) {
  const p = tts && tts.prepare;
  $('cpu-tts').hidden = !p;
  if (p) setText('cpu-tts', t('ov.ttsPrepare', [p.done, p.total]));
}

/* Background work that keeps the CPU busy for a while, from the latest statistics (polled on every view):
   per reason its name, the text "busy.<name>" and what fills that text, or null while it does not run. */
const BUSY = [
  ['prepare', (s) => s.tts && s.tts.prepare ? [s.tts.prepare.done, s.tts.prepare.total] : null],

];

function renderBusy(s) {
  const texts = BUSY.map(([name, args]) => { const a = args(s); return a && t('busy.' + name, a); }).filter(Boolean);
  $('busy').hidden = !texts.length;
  setText('busy-text', texts.join(' '));
}

function renderMem(mem) {
  const total = mem.total_kb;
  const used = total != null && mem.available_kb != null ? total - mem.available_kb : null;
  const known = used != null && total > 0;
  setText('mem-pct', known ? (100 * used / total).toFixed(0) + ' %' : DASH);
  setBar('mem-bar', known ? used / total : 0);
  setText('mem-used', fmtBytes(used != null ? used * 1024 : null));
  setText('mem-total', fmtBytes(total != null ? total * 1024 : null));
}

function addTempRow(name) {
  const row = el('div', 'temp');
  const chart = svg('svg', { viewBox: '0 0 100 24', preserveAspectRatio: 'none', 'aria-hidden': 'true' });
  const line = chart.appendChild(svg('polyline', {}));
  const val = el('span', 'val');
  row.append(el('span', '', name), chart, val);
  $('temps').append(row);
  const entry = { val, line, history: [] };
  tempRows.set(name, entry);
  return entry;
}

function sparkPoints(history) {
  const lo = Math.min(...history), hi = Math.max(...history);
  const span = Math.max(hi - lo, 2);              /* at least 2 °C so noise stays flat */
  const base = (lo + hi) / 2 - span / 2;
  const step = 100 / Math.max(history.length - 1, 1);   /* the stored window spans the full width */
  return history.map((c, i) =>
    (i * step).toFixed(1) + ',' + (22 - (c - base) / span * 20).toFixed(1)).join(' ');
}

function renderTemps(temps) {
  for (const x of temps) {
    const row = tempRows.get(x.name) || addTempRow(x.name);
    if (x.c == null) { row.val.textContent = DASH; continue; }
    row.history.push(x.c);
    if (row.history.length > HISTORY) row.history.shift();
    row.val.textContent = fix(x.c, 1) + ' °C';
    row.line.setAttribute('points', sparkPoints(row.history));
  }
}

function setPill(id, text, cls) {
  $(id).textContent = text;
  $(id).className = 'pill ' + cls;
}

/* A tile of the overview: its value and its colour ('on', 'warn' or none). */
function setTile(id, text, cls) {
  $(id).className = 'tile ' + cls;
  $(id).querySelector('b').textContent = text;
}

function renderSensors(s) {
  const light = s.light || {};                    /* null without a sensor */
  setText('light-vis', light.visible ?? DASH);
  setText('light-ir', light.ir ?? DASH);
  setText('lr-light', light.visible ?? DASH);
  setText('lr-mic', t(s.mic_muted ? 'ov.muted' : 'ov.live'));
  setTile('t-mic', t(s.mic_muted ? 'ov.muted' : 'ov.live'), s.mic_muted ? 'warn' : 'on');
  setTile('t-dsp', t(s.dsp ? 'com.running' : 'com.notRunning'), s.dsp ? 'on' : '');
  dspRunning = !!s.dsp;
  renderSvcPills();
}

/* A service's state pill: what runs now and, while a change waits for the reboot, what it will be then. */
function svcPill(id, name, enabled, running) {
  const on = svcOn[name] ?? enabled;           /* the switch: from the next start on */
  const [text, cls] = !on && running ? [t('svc.offAfter'), 'on']
    : on && !running && pending.has('feature.' + name) ? [t('svc.onAfter'), '']
    : !on ? [t('com.off'), ''] : [t(running ? 'com.running' : 'com.notRunning'), running ? 'on' : ''];
  setPill(id, text, cls);
}

let dspRunning = null;          /* from the statistics */
let lastNet = null;             /* the last ?network answer */

function renderSvcPills() {
  if (dspRunning != null) svcPill('sd-dsp', 'dsp', svcOn.dsp ?? dspRunning, dspRunning);

}

/* The overview's tiles beyond the statistics: the assistant (its services, the speech model, whether the
   microphones run), the next timer or alarm, the phone connected over Bluetooth. Over Wi-Fi only the
   services are known. Asked every OVERVIEW_MS while the overview shows. */
const OVERVIEW_MS = 5000;
let svcOn = {};                 /* service -> enabled (from the next start on), from ?services */
let phones = null;              /* the paired phones (?bt_devices), null until known */
let voiceNow = null;            /* the last ?voice answer, for the overview */

async function refreshOverview() {
  try { svcOn = Object.fromEntries((await api('services')).services.map((s) => [s.name, s.enabled])); } catch (err) { return; }
  if (isAdmin()) {
    try { voiceNow = await api('voice'); } catch (err) { voiceNow = null; }

  }
  renderTiles();
}

/* The voice assistant now, for a tile or a pill: [text, class] */
function assistantState() {
  return [DASH, ''];
}

function renderTiles() {
  const [va, vcls] = assistantState();
  setTile('t-voice', va, vcls);
  const b = bluetooth;
  if (b) {
    const on = b.present && b.powered && b.speaker;
    const phone = on && phones && phones.find((p) => p.connected);
    setTile('t-bt', phone ? phone.name || t('bt.noName') : t(!on ? 'com.off' : b.pairing ? 'bt.pairing' : 'bt.ready'), on ? 'on' : '');
  }
}

function renderNet(s, prev) {
  setText('net-rx-total', fmtBytes(s.net.rx_bytes));
  setText('net-tx-total', fmtBytes(s.net.tx_bytes));
  const dt = prev && s.uptime != null && prev.uptime != null ? s.uptime - prev.uptime : 0;   /* device time, immune to poll jitter */
  if (dt <= 0) return;
  const rate = (cur, old) => cur == null || old == null ? DASH : fmtBytes(Math.max(0, cur - old) / dt) + '/s';
  setText('net-rx', rate(s.net.rx_bytes, prev.net.rx_bytes));
  setText('net-tx', rate(s.net.tx_bytes, prev.net.tx_bytes));
}

function renderRails(rails) {
  $('rails').replaceChildren(...rails.map((r) => {
    const row = el('div');
    row.append(el('dt', '', r.name), el('dd', '', r.mv == null ? DASH : fix(r.mv / 1000, 3) + ' V'));
    return row;
  }));
}

function renderStats(s) {
  renderSystem(s);
  renderCpu(s.cpu, prevStats);
  renderTtsNote(s.tts);
  renderBusy(s);
  renderMem(s.mem);
  renderTemps(s.temps);
  renderSensors(s);
  renderNet(s, prevStats);
  renderRails(s.rails);
  renderRing(s.ring || []);
  renderVolume(s.volume);
  renderPlayer(s.player);
  if (prevStats && s.uptime != null && prevStats.uptime != null && s.uptime < prevStats.uptime) rebooted();

  statsAt = performance.now();
  prevStats = s;
  if (view === 'overview') renderTiles();
}

/* ---------- the speaker from above, with its light ring: on the overview, under Light ring and under Voice ---------- */

const RING_LEDS = 12;
const LED_CCW = 5;              /* each LED sits a little counter-clockwise of its button (README "LED ring") */
let speakerDrawings = 0;

let speakerTop;
const leds = [];   /* per LED of each light ring drawing: [light, glow, index] */

function initRing() {
  for (const s of document.querySelectorAll('.ringsvg')) {
    speakerTop(s, 1).forEach(([seg, glow], i) => {
      seg.appendChild(svg('title', {}));
      leds.push([seg, glow, i]);
    });
  }
}

/*
 * The ring diffuses its LEDs, and they are far brighter than a screen at low
 * PWM values: draw the hue at full value and the brightness as opacity, lifted
 * with a gamma curve so dim states stay visible.
 */
function renderRing(ring) {
  for (const [seg, glow, i] of leds) {
    const rgb = (ring[i] || [0, 0, 0]).map((v) => Math.min(255, Math.max(0, v || 0)));
    const peak = Math.max(0, ...rgb);
    const hue = peak > 0 ? 'rgb(' + rgb.map((v) => Math.round(v * 255 / peak)).join(',') + ')' : 'transparent';
    const alpha = peak ? Math.pow(peak / 255, 0.45) : 0;
    seg.style.stroke = hue;
    seg.style.opacity = alpha;
    glow.style.stroke = hue;
    glow.style.opacity = alpha * 0.8;
    seg.firstChild.textContent = 'LED ' + (i + 1) + ': ' + rgb.join(', ');
  }
}

/* ---------- volume: the same control on the overview, next to the player and under Sound ---------- */

const VOLUME_DEBOUNCE_MS = 150;
const VOLUME_HOLD_MS = 1500;    /* ignore polled values this long after the user moved the slider */
const volSliders = document.querySelectorAll('.vol');
const muteButtons = document.querySelectorAll('.mute');
let volume = null;
let volumeTouched = 0;
let volumeTimer;

/* info: the line under the slider, under Sound in full ([level, muted]); on the overview (data-short) only
   whether it is muted */
function showVolume(percent, info) {
  for (const s of volSliders) {
    if (percent != null) s.value = percent;
    s.style.setProperty('--b', s.value + '%');      /* the filled part of the track */
  }
  for (const e of document.querySelectorAll('.vol-pct')) e.textContent = (percent ?? DASH) + ' %';
  if (info == null) return;
  for (const e of document.querySelectorAll('.vol-info')) {
    e.textContent = 'short' in e.dataset ? info[1] || '' : info.filter(Boolean).join('  ·  ');
    e.hidden = !e.textContent;
  }
}

function renderVolume(v) {
  volume = v;
  for (const c of [...volSliders, ...muteButtons]) c.disabled = !v;
  if (!v) { showVolume(null, [t('com.volumeOff'), t('com.volumeOff')]); return; }
  for (const b of muteButtons) {
    b.setAttribute('aria-pressed', String(v.muted));
    b.title = t(v.muted ? 'com.unmute' : 'com.mute');
    b.setAttribute('aria-label', b.title);
    setIcon(b, v.muted ? 'mute' : 'vol');
  }
  if (Date.now() - volumeTouched < VOLUME_HOLD_MS) return;
  /* volume 0 is silent: the speaker is muted there too */
  showVolume(v.muted ? 0 : v.percent, [v.db != null ? t('snd.level', [fix(v.db, 1) + ' dB']) : '', v.muted || v.percent === 0 ? t('ov.muted') : '']);
}

function initVolume() {
  for (const s of volSliders) {
    s.addEventListener('input', () => {
      volumeTouched = Date.now();
      showVolume(s.value);
      clearTimeout(volumeTimer);
      volumeTimer = setTimeout(() => command('volume=' + s.value), VOLUME_DEBOUNCE_MS);
    });
  }
  for (const b of muteButtons) {
    b.addEventListener('click', async () => {
      if (volume && await command('mute=' + (volume.muted ? 0 : 1))) refreshStats();
    });
  }
}

/* ---------- player ---------- */

const SEEK_STEP_S = 5;
let player = { state: 'stopped', id: null, title: null, elapsed: 0, duration: 0 };
let songs = [];

function renderPlayer(p) {
  player = p;
  const active = p.id != null;
  const playing = p.state === 'playing';
  const title = active ? p.title || p.id : t('pl.nothing');
  const state = t(playing ? 'pl.playing' : p.state === 'paused' ? 'pl.paused' : 'pl.stopped');
  for (const id of ['p-title', 'np-title']) {
    $(id).textContent = title;
    $(id).classList.toggle('muted', !active);
  }
  setText('p-state', active ? state : '');
  setText('np-sub', active ? state + '  ·  ' + fmtTime(p.elapsed) + ' / ' + fmtTime(p.duration) : t('pl.idle'));
  setText('p-el', fmtTime(p.elapsed));
  setText('p-dur', fmtTime(p.duration));
  setBar('p-fill', p.duration > 0 ? p.elapsed / p.duration : 0);
  $('p-bar').classList.toggle('idle', !active);
  $('p-bar').setAttribute('aria-valuemax', Math.round(p.duration || 0));
  $('p-bar').setAttribute('aria-valuenow', Math.round(p.elapsed || 0));
  for (const id of ['p-toggle', 'np-toggle']) {
    setIcon($(id), playing ? 'pause' : 'play');
    $(id).title = t(playing ? 'pl.pause' : 'pl.play');
    $(id).setAttribute('aria-label', $(id).title);
  }
  renderTransport();
  markCurrentSong();
}

/* With an empty library and nothing loaded, the buttons have nothing to play: off, and a way to add songs. */
function renderTransport() {
  const active = player.id != null, empty = !songs.length && !active, known = empty && storage != null;
  for (const id of ['p-toggle', 'p-prev', 'p-next']) $(id).disabled = empty;
  $('p-stop').disabled = player.state === 'stopped';
  $('p-add').hidden = !known;
  if (!active) setText('p-state', t(known ? 'pl.empty' : 'pl.pick'));
  if (!active) setText('np-sub', t(known ? 'pl.empty' : 'pl.idle'));
}

function refreshPlayer() { return poll('player', renderPlayer); }

async function playerCommand(query) {
  if (await command(query)) refreshPlayer();
}

/* Play/pause button: pause when playing, resume when paused, else start the current or first song. */
function togglePlay() {
  if (player.state === 'playing') return playerCommand('pause');
  if (player.state === 'paused') return playerCommand('resume');
  const id = player.id || (songs[0] && songs[0].id);
  if (id) return playerCommand('play=' + encodeURIComponent(id));
  toast(t('pl.empty'));
}

function seekTo(seconds) {
  if (player.id == null || !(player.duration > 0)) return;
  const t = Math.min(player.duration, Math.max(0, seconds));
  playerCommand('seek=' + t.toFixed(1));
}

function initPlayer() {
  $('p-prev').addEventListener('click', () => playerCommand('prev'));
  $('p-next').addEventListener('click', () => playerCommand('next'));
  $('p-stop').addEventListener('click', () => playerCommand('stop'));
  $('p-toggle').addEventListener('click', togglePlay);
  $('np-toggle').addEventListener('click', togglePlay);
  $('p-add').addEventListener('click', () => $('files').click());
  $('p-bar').addEventListener('click', (e) => {
    const box = $('p-bar').getBoundingClientRect();
    seekTo((e.clientX - box.left) / box.width * player.duration);
  });
  $('p-bar').addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight') seekTo(player.elapsed + SEEK_STEP_S);
    else if (e.key === 'ArrowLeft') seekTo(player.elapsed - SEEK_STEP_S);
  });
}

/* ---------- library ---------- */

let storage = null;             /* { used, limit } once ?songs has answered */

function markCurrentSong() {
  for (const li of $('songs').children) li.classList.toggle('current', li.dataset.id === player.id);
}

function songRow(song) {
  const li = el('li');
  li.dataset.id = song.id;
  const play = iconButton('play', t('pl.play'), 'round');
  play.addEventListener('click', () => playerCommand('play=' + encodeURIComponent(song.id)));
  const del = iconButton('trash', t('mu.delete'), 'ghost');
  confirmClick(del, 'mu.deleteAsk', async () => {
    await command('delete=' + encodeURIComponent(song.id));
    refreshSongs();
    refreshPlayer();
  });
  li.append(play, stack(song.title, (song.duration == null ? DASH : fmtTime(song.duration)) + '  ·  ' + fmtBytes(song.bytes)), del);
  return li;
}

function renderSongs(data) {
  songs = data.songs;
  storage = { used: data.used_bytes, limit: data.limit_bytes };
  /* an empty library still takes the few bytes of its directory: none, as far as the owner can tell */
  setText('storage', t(songs.length === 1 ? 'mu.song' : 'mu.songs', [songs.length]) + '  ·  ' +
    t('mu.of', [fmtBytes(songs.length ? storage.used : 0), fmtBytes(storage.limit)]));
  setBar('storage-bar', storage.limit > 0 ? storage.used / storage.limit : 0);
  $('songs').replaceChildren(...songs.map(songRow));
  $('songs-empty').hidden = songs.length > 0;
  markCurrentSong();
  renderTransport();
}

function refreshSongs() { return poll('songs', renderSongs); }

/* ---------- upload: decode, resample to 48 kHz S16 stereo WAV, POST ---------- */

const RATE = 44100;
const CHANNELS = 2;
const WAV_HEADER = 44;
const queue = [];
let uploading = false;

/* Decode any browser-supported format to 48 kHz stereo. decodeAudioData already resamples to the
   context rate; only a different channel count (or an engine that kept the file's rate) needs the
   extra render pass, which up/downmixes and resamples. */
async function decodeToStereo(file) {
  const bytes = await file.arrayBuffer();
  const decoded = await new OfflineAudioContext(CHANNELS, 1, RATE).decodeAudioData(bytes);
  if (decoded.numberOfChannels === CHANNELS && decoded.sampleRate === RATE) return decoded;
  const ctx = new OfflineAudioContext(CHANNELS, decoded.length, RATE);
  const src = ctx.createBufferSource();
  src.buffer = decoded;
  src.connect(ctx.destination);
  src.start();
  return ctx.startRendering();
}

/* Canonical 44-byte header + interleaved S16LE. */
function encodeWav(buf) {
  const frames = buf.length, dataBytes = frames * CHANNELS * 2;
  const out = new ArrayBuffer(WAV_HEADER + dataBytes);
  const v = new DataView(out);
  const tag = (at, s) => { for (let i = 0; i < 4; i++) v.setUint8(at + i, s.charCodeAt(i)); };
  tag(0, 'RIFF'); v.setUint32(4, 36 + dataBytes, true); tag(8, 'WAVE');
  tag(12, 'fmt '); v.setUint32(16, 16, true);
  v.setUint16(20, 1, true);                       /* PCM */
  v.setUint16(22, CHANNELS, true);
  v.setUint32(24, RATE, true);
  v.setUint32(28, RATE * CHANNELS * 2, true);     /* byte rate */
  v.setUint16(32, CHANNELS * 2, true);            /* block align */
  v.setUint16(34, 16, true);
  tag(36, 'data'); v.setUint32(40, dataBytes, true);
  const left = buf.getChannelData(0), right = buf.getChannelData(1);
  /* Int16Array writes in host byte order: assumes a little-endian host (every current browser platform). */
  const pcm = new Int16Array(out, WAV_HEADER, frames * CHANNELS);
  for (let i = 0, at = 0; i < frames; i++) {
    pcm[at++] = toS16(left[i]);
    pcm[at++] = toS16(right[i]);
  }
  return out;
}

function toS16(sample) {
  const s = Math.min(1, Math.max(-1, sample));
  return Math.round(s < 0 ? s * 32768 : s * 32767);
}

/* POST the WAV; resolves with the parsed response, rejects like api(). */
function postWav(wav, title, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/upload?title=' + encodeURIComponent(title));
    xhr.setRequestHeader('Content-Type', 'application/octet-stream');
    xhr.setRequestHeader('X-CMCC-Request','1');
    xhr.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(e.loaded / e.total); };
    xhr.onerror = xhr.onabort = () => reject(new Error('network'));
    xhr.onload = () => {
      let json;
      try { json = JSON.parse(xhr.responseText); } catch (e) { return reject(new Error('bad response')); }
      if (xhr.status !== 201) reject(new Error('HTTP ' + xhr.status));
      else if (json.error) reject(new ApiError(json.error));
      else resolve(json);
    };
    xhr.send(wav);
  });
}

function uploadRow(title) {
  const li = el('li');
  const status = el('span', '', t('up.waiting'));
  const bar = el('progress');
  bar.max = 1;
  bar.value = 0;
  li.append(icon('up'), stack(title, status), bar);
  $('uploads').append(li);
  return {
    step(text, frac) {
      status.textContent = text;
      if (frac == null) bar.removeAttribute('value'); else bar.value = frac;
    },
    finish(text, failed) {
      status.textContent = text;
      status.classList.toggle('err', failed);
      bar.remove();
      if (!failed) setTimeout(() => li.remove(), 4000);
    },
  };
}

async function uploadOne(job) {
  let wav;
  try {
    job.row.step(t('up.decoding'));
    wav = encodeWav(await decodeToStereo(job.file));
  } catch (err) {
    job.row.finish(t('up.cannot'), true);
    return;
  }
  try {
    if (storage && storage.used != null && storage.limit != null && storage.used + wav.byteLength > storage.limit) {
      throw new ApiError(t('up.full', [fmtBytes(wav.byteLength)]));
    }
    job.row.step(t('up.uploading', [0]), 0);
    await postWav(wav, job.title, (f) => job.row.step(t('up.uploading', [Math.round(f * 100)]), f));
    job.row.finish(t('up.done'), false);
  } catch (err) {
    job.row.finish(describe(err), true);
  }
  await refreshSongs();
}

/* Files are processed strictly one after the other: one decoded song in memory at a time. */
async function drainQueue() {
  if (uploading) return;
  uploading = true;
  while (queue.length) await uploadOne(queue.shift());
  uploading = false;
}

function enqueueFiles(files) {
  for (const file of files) {
    const title = file.name.replace(/\.[^.]+$/, '') || file.name;
    queue.push({ file, title, row: uploadRow(title) });
  }
  drainQueue();
}

function initUpload() {
  const drop = $('drop');
  $('files').addEventListener('change', () => {
    enqueueFiles($('files').files);
    $('files').value = '';
  });
  /* Swallow drops anywhere on the page so a near miss does not navigate away. */
  addEventListener('dragover', (e) => e.preventDefault());
  addEventListener('drop', (e) => e.preventDefault());
  drop.addEventListener('dragover', () => drop.classList.add('over'));
  drop.addEventListener('dragleave', () => drop.classList.remove('over'));
  drop.addEventListener('drop', (e) => {
    drop.classList.remove('over');
    enqueueFiles(e.dataTransfer.files);
  });
}

/* ---------- network ---------- */

const NETWORK_MS = 3000;
const WIFI_SCAN_MS = 20000;
const BT_SCAN_MS = 25000;       /* discovery runs about 10 s on each transport */
let bluetooth = null;

function fmtBand(mhz) {
  if (mhz == null) return DASH;
  return (mhz >= 5925 ? '6' : mhz >= 4900 ? '5' : fix(2.4, 1)) + ' GHz  ·  ' + mhz + ' MHz';
}

/* the signal as a word, for the overview: as many as bars() lights */
const SIGNAL_WORDS = ['ov.sig1', 'ov.sig1', 'ov.sig2', 'ov.sig3', 'ov.sig4'];

function renderNetwork(n) {
  lastNet = n;
  const w = wifi = n.wifi;
  renderSetupWifi();
  const up = w.state === 'connected';
  setPill('wifi-state', t(up ? 'wf.connected' : w.state === 'absent' ? 'wf.unavailable' : 'wf.notConnected'), up ? 'on' : '');
  const name = (w.ssid != null && ssidFromIw(w.ssid)) || t(up ? 'wf.hidden' : 'wf.none');
  setText('wifi-ssid', w.state === 'absent' ? t('wf.absent') : name);
  $('wifi-ssid').classList.toggle('muted', !up);
  $('wifi-bars').replaceChildren(bars(up ? w.signal : null));
  setTile('t-wifi', up ? name : t(w.state === 'absent' ? 'com.off' : 'wf.notConnected'), up ? 'on' : '');
  const lit = w.signal == null ? 0 : w.signal >= -55 ? 4 : w.signal >= -67 ? 3 : w.signal >= -78 ? 2 : 1;
  setText('t-wifi-sig', up && lit ? ' · ' + t(SIGNAL_WORDS[lit]) : '');
  setText('wifi-signal', w.signal == null ? DASH : w.signal + ' dBm');
  setText('wifi-band', fmtBand(w.freq));
  setText('wifi-rate', w.bitrate == null ? DASH : (lang === 'de' ? String(w.bitrate).replace('.', ',') : w.bitrate) + ' Mbit/s');
  setText('wifi-ipv4', w.ipv4.join(', ') || DASH);
  setText('wifi-ipv6', w.ipv6.join(', ') || DASH);
  setText('wifi-saved', w.configured ?? t('wf.savedNone'));
  adminOnly($('wifi-forget'), !w.configured);
  adminOnly($('wifi-scan'), w.state === 'absent');
  adminOnly($('wifi-other'), w.state === 'absent');

  const b = bluetooth = n.bluetooth;
  setText('bt-state', !b.present ? t('bt.absent') : t(b.powered ? 'com.on' : 'com.off'));
  setText('bt-name', b.name || DASH);
  setText('bt-addr', b.address || DASH);
  setText('bt-speaker', !b.speaker ? t('bt.speakerOff') : t(b.pairing ? 'bt.pairing' : 'bt.ready'));
  adminOnly($('bt-power'), !b.present);
  $('bt-power').setAttribute('aria-checked', String(!!b.powered));
  adminOnly($('bt-scan'), !b.present || !b.powered);
  adminOnly($('bt-pair'), !b.speaker);
  $('bt-pair').textContent = t(b.pairing ? 'bt.stopPairing' : 'bt.pairing');
  $('bt-pair').classList.toggle('pri', !!b.pairing);
  if (!b.speaker) $('bt-paired').replaceChildren(el('li', 'empty', t('bt.speakerIsOff')));
  else if (isAdmin()) refreshPaired();
  else $('bt-paired').replaceChildren(el('li', 'empty', t('vc.usbShown')));
  renderTiles();

  renderSvcPills();
}

function refreshNetwork() { return poll('network', renderNetwork); }

/* iw prints every SSID byte that is not plain printable ASCII (backslash and edge spaces included)
   as \xNN: back to bytes, read as UTF-8. Hidden networks come out as empty or all zero bytes. */
function ssidFromIw(s) {
  const bytes = [];
  for (let i = 0; i < s.length; i++) {
    const hex = s[i] === '\\' && /^x[0-9a-fA-F]{2}$/.test(s.slice(i + 1, i + 4));
    bytes.push(hex ? parseInt(s.slice(i + 2, i + 4), 16) : s.charCodeAt(i));
    if (hex) i += 3;
  }
  return bytes.some((b) => b !== 0) ? new TextDecoder().decode(new Uint8Array(bytes)) : null;
}

/* The kind of protection a scan reports, as people write it: WPA2, WPA2/WPA3, Open */
function secName(s) { return has('wf.sec.' + s) ? t('wf.sec.' + s) : s.toUpperCase(); }

/* A network found by a scan. Only WPA2-Personal is set up (also in WPA2/WPA3 mixed mode): the others say so in
   the row; the network the speaker is on says so instead of offering to join it again. open(ssid, li): the
   form to join, under the row. */
function wifiRow(net, open) {
  const li = el('li');
  const here = !!wifi && wifi.state === 'connected' && wifi.ssid != null && ssidFromIw(wifi.ssid) === net.ssid;
  let act;
  if (here) act = el('span', 'pill on', t('wf.connected'));
  else if (!net.security.startsWith('wpa2')) act = el('span', 'need', t('wf.wpa2Only'));
  else {
    act = el('button', '', t('wf.connect'));
    act.addEventListener('click', () => open(net.ssid, li));
    adminOnly(act, false);
  }
  li.append(bars(net.signal), stack(net.ssid, el('span', 'pill', secName(net.security)),
    el('span', 'num', net.bands.split(' ').map((g) => lang === 'de' ? g.replace('.', ',') : g).join(' + ') + ' GHz'),
    el('span', 'num', net.signal + ' dBm')), act);
  return li;
}

/* The Network view's scan, or the setup's with its own button, list and form. The form goes back above the
   list first: the rows it may sit in are replaced. */
async function scanWifi(btn = $('wifi-scan'), list = $('wifi-list'), open = openWifiForm, form = $('wifi-form')) {
  btn.disabled = true;
  btn.textContent = t('com.scanning');
  try {
    const d = await api('wifi_scan', null, WIFI_SCAN_MS);
    const nets = d.networks.map((n) => ({ ...n, ssid: ssidFromIw(n.ssid) })).filter((n) => n.ssid != null);
    form.hidden = true;
    list.before(form);
    list.replaceChildren(...(nets.length ? nets.map((n) => wifiRow(n, open)) : [el('li', 'empty', t('wf.noneFound'))]));
  } catch (err) {
    toast(describe(err));
  } finally {
    btn.disabled = false;
    btn.textContent = t('com.scan');
  }
}

/* The form to join a network: in the row of the one picked, or above the list for one typed in (li null). */
function placeJoinForm(form, list, ssidIn, passIn, ssid, li) {
  if (li) li.append(form); else list.before(form);
  form.hidden = false;
  ssidIn.value = ssid || '';
  ssidIn.hidden = !!li;
  passIn.value = '';
  (ssid ? passIn : ssidIn).focus();
}

function openWifiForm(ssid, li) { placeJoinForm($('wifi-form'), $('wifi-list'), $('wifi-ssid-in'), $('wifi-pass-in'), ssid, li); }

function btRow(d) {
  const li = el('li');
  li.append(bars(d.rssi), stack(d.name || t('bt.noName'), el('span', 'num', d.address), el('span', 'pill', d.type),
    el('span', 'num', d.rssi + ' dBm')));
  return li;
}

/* Phones paired with the speaker; admin only, so quiet on failure. */
async function refreshPaired() {
  let d;
  try { d = await api('bt_devices'); } catch { return; }
  phones = d.devices;
  renderTiles();
  $('bt-paired').replaceChildren(...(d.devices.length ? d.devices.map((p) => {
    const li = el('li');
    const forget = el('button', 'ghost danger', t('bt.forget'));
    confirmClick(forget, 'com.really', async () => {
      if (await command('bt_forget=' + p.address)) {
        toast(t('bt.forgotten', [p.name || p.address]), true);
        refreshPaired();
      }
    });
    li.append(stack(p.name || t('bt.noName'), el('span', 'num', p.address),
      el('span', p.connected ? 'pill on' : 'pill', t(p.connected ? 'bt.connected' : 'bt.pairedOne'))), forget);
    return li;
  }) : [el('li', 'empty', t('bt.noPhone'))]));
}

async function scanBluetooth() {
  const btn = $('bt-scan');
  btn.disabled = true;
  btn.textContent = t('com.scanning');
  try {
    const d = await api('bt_scan', null, BT_SCAN_MS);
    const devs = d.devices.sort((a, b) => b.rssi - a.rssi);
    $('bt-list').replaceChildren(...(devs.length ? devs.map(btRow) : [el('li', 'empty', t('bt.noneFound'))]));
  } catch (err) {
    toast(describe(err));
  } finally {
    btn.textContent = t('com.scan');
    adminOnly(btn, !(bluetooth && bluetooth.powered));
  }
}

function initNetwork() {
  $('wifi-scan').addEventListener('click', () => scanWifi());
  $('wifi-other').addEventListener('click', () => openWifiForm(''));
  $('wifi-cancel').addEventListener('click', () => {
    $('wifi-form').hidden = true;
    $('wifi-pass-in').value = '';
  });
  $('wifi-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const ssid = $('wifi-ssid-in').value, pass = $('wifi-pass-in').value;
    if (/[\r\n]/.test(ssid + pass)) return toast(t('wf.lineBreaks'));
    const btn = e.submitter;
    if (btn) btn.disabled = true;
    const ok = await command('wifi_connect', OCTET(ssid + '\n' + pass), 15000);
    if (btn) btn.disabled = false;
    if (!ok) return;
    $('wifi-pass-in').value = '';
    $('wifi-form').hidden = true;
    toast(t('wf.joining', [ssid]), true);
    refreshNetwork();
  });
  confirmClick($('wifi-forget'), 'wf.forgetAsk', async () => {
    if (await command('wifi_forget')) {
      toast(t('wf.forgotten'), true);
      refreshNetwork();
    }
  });
  $('bt-power').addEventListener('click', async () => {
    if (!bluetooth) return;
    $('bt-power').disabled = true;
    await command('bt_power=' + (bluetooth.powered ? 'off' : 'on'), true, 8000);
    await refreshNetwork();
    adminOnly($('bt-power'), !(bluetooth && bluetooth.present));
  });
  $('bt-scan').addEventListener('click', scanBluetooth);
  $('bt-pair').addEventListener('click', async () => {
    const stop = bluetooth && bluetooth.pairing;
    $('bt-pair').disabled = true;
    if (await command(stop ? 'bt_pair=stop' : 'bt_pair')) toast(t(stop ? 'bt.pairEnded' : 'bt.pairOn'), true);
    refreshNetwork();
  });
}

/* ---------- services and settings ---------- */

/* Each service and setting has its place in a category: the lists with data-rows name what they hold,
   "svc:<service>" or "<feature>.<key>", and are filled from what the device reports; a card about one service
   has its switch in its head (data-switch). Whatever is in none of them (a newer image has more) goes to
   "Advanced" of its feature's category, by HOME, or else to System: nothing the device offers is missing from
   the page. A change is sent at once and the row says what became of it: saved, or saved and waiting for a
   reboot (the device's answer says which). */

const HOME = { volume: 'sound', dsp: 'sound', aux: 'sound', speaker: 'sound', voice: 'voice', assistant: 'voice', ring: 'ring', visualizer: 'ring',
  bootanim: 'ring', wifi: 'wifi', airplay: 'wifi', dlna:'wifi', bluetooth: 'bluetooth',
  webui: 'security' };

const NOT_LISTED = ['wifi.ssid', 'wifi.passphrase', 'bluetooth.name', 'airplay.name'];
const SECRET = ['passphrase', 'secret', 'crypt'];   /* never sent back: the device only says "(set)" */
const TEXT = [...SECRET, 'CC', 'ssid', 'label'];    /* typed in; any other word is the one value allowed */

/* A question before a service's switch is sent, ask(on), with the red button: each opens or closes a way into
   the speaker. Names and explanations are in STRINGS ("feature.<service>", ":help"); one without them shows with
   the device's own name and description. */
const askSwitch = (name) => ask(t('feature.' + name + ':ask'), t('feature.' + name + ':askText'), t('feature.' + name + ':askYes'), true);
const SERVICES = {
  webui: { ask: (on) => on || askSwitch('webui') },
};

/* "Reachable from: All networks" opens a port to everyone on the Wi-Fi: asked first, with the red button */
const askListen = (feature) => ask(t(feature + '.listen:ask'), t(feature + '.listen:askText'), t('listen.askYes'), true);
const listenAsk = (feature) => ({ ask: (v) => v !== 'any' || askListen(feature) });

const fmtDb = (v) => (v > 0 ? '+' : v < 0 ? '−' : '') + Math.abs(v) + ' dB';

/* How a setting is shown (names, explanations and the names of values are in STRINGS): unit, fmt(number),
   step: for a range; invert: the range runs the other way (right is less of the value); live: sent while the
   slider moves; when(value of): the setting only shows while this holds; ask(value): resolves to false to
   keep the value as it is. */
const SETTINGS = {
  'volume.initial': { unit: '%' },
  /* the attenuation at full volume, as the owner thinks of it: how loud full volume is, quiet to full */
  'volume.max_attenuation': { invert: true, fmt: (v) => v ? '−' + v + ' dB' : t('volume.max_attenuation:full') },
  'dsp.bass': { fmt: fmtDb, live: true },
  'dsp.mid': { fmt: fmtDb, live: true },
  'dsp.treble': { fmt: fmtDb, live: true },
  'dsp.boost': { fmt: fmtDb, live: true },
  'ring.min_brightness': { unit: '%' },
  'bluetooth.pair_seconds': { step: 10, fmt: (v) => v >= 60 ? Math.floor(v / 60) + ' min' + (v % 60 ? ' ' + v % 60 + ' s' : '') : v + ' s' },
  'webui.storage_mb': { unit: 'MB', step: 16 },

};

/* Time zones as POSIX TZ strings (what the device stores) and the key of their cities; any other is typed in. */
const ZONES = [
  ['UTC0', 'tz.utc'],
  ['GMT0BST,M3.5.0/1,M10.5.0', 'tz.london'],
  ['CET-1CEST,M3.5.0,M10.5.0/3', 'tz.berlin'],
  ['EET-2EEST,M3.5.0/3,M10.5.0/4', 'tz.helsinki'],
  ['<+03>-3', 'tz.istanbul'],
  ['<+04>-4', 'tz.dubai'],
  ['IST-5:30', 'tz.india'],
  ['<+07>-7', 'tz.bangkok'],
  ['<+08>-8', 'tz.beijing'],
  ['JST-9', 'tz.tokyo'],
  ['AEST-10AEDT,M10.1.0,M4.1.0/3', 'tz.sydney'],
  ['NZST-12NZDT,M9.5.0,M4.1.0/3', 'tz.auckland'],
  ['<-03>3', 'tz.saopaulo'],
  ['EST5EDT,M3.2.0,M11.1.0', 'tz.newyork'],
  ['CST6CDT,M3.2.0,M11.1.0', 'tz.chicago'],
  ['MST7MDT,M3.2.0,M11.1.0', 'tz.denver'],
  ['MST7', 'tz.phoenix'],
  ['PST8PDT,M3.2.0,M11.1.0', 'tz.la'],
  ['AKST9AKDT,M3.2.0,M11.1.0', 'tz.anchorage'],
  ['HST10', 'tz.honolulu'],
];

const rows = new Map();         /* "<feature>.<key>" -> the setting's row: { s, m, li, reset } */


let pending = new Set();

const waits = new Map();        /* name as in the pending list -> its row's mark(waits) */

function renderPending() {
  $('pending').hidden = $('wz-reboot').hidden = !pending.size;
  for (const [name, mark] of waits) mark(pending.has(name));
  renderSvcPills();
}

async function refreshPending() {
  if (!isAdmin()) return;       /* the list is for the USB network only, as the settings are */
  try {
    pending = new Set((await api('pending')).pending);
  } catch (err) {
    return;
  }
  renderPending();
}

/* The device is back from a reboot: nothing waits any more, and services may have changed. */
function rebooted() {
  clearTimeout(restarting);
  restarting = 0;

  pending = new Set();
  renderPending();
  refreshPending();
  if (CONF_VIEWS.includes(view)) refreshConfig();

}

/* A restart interrupts music, timers and alarms: asked first. Until the device is back (or RESTART_MS), its
   silence is expected, and the banner says so calmly. */
const RESTART_MS = 180000;

async function reboot() {
  if (!await ask(t('sys.rebootQ'), t('sys.rebootText'), t('sys.reboot'))) return;
  if (!await command('reboot')) return;
  clearTimeout(restarting);
  restarting = setTimeout(() => { restarting = 0; }, RESTART_MS);
  toast(t('com.rebooting'), true);
}

function isAdmin() { return !!auth && auth.admin; }

/* The row of a service or setting: its name, whether it waits for a reboot, what became of the last
   change, an explanation, and room for the control. `id` is its name in the pending list, `tech` how a
   shell would name it. */
function configRow(label, help, tech, id) {
  const li = el('li', 'set'), text = el('span', 'stack'), name = el('span', 'name', label);
  const wait = el('span', 'st boot'), st = el('span', 'st'), ctl = el('span', 'ctl');
  let timer;
  st.setAttribute('role', 'status');
  /* on a phone the explanation opens with the (i) beside the name */
  if (help) {
    const info = iconButton('info', t('cfg.help'), 'ghost info');
    info.setAttribute('aria-expanded', 'false');
    info.addEventListener('click', () => info.setAttribute('aria-expanded', String(li.classList.toggle('open'))));
    name.append(info);
  }
  name.append(wait, st);
  name.title = tech;
  text.append(name, el('span', 'meta', help));
  li.append(text, ctl);
  waits.set(id, (on) => { wait.textContent = on ? t('cfg.afterReboot') : ''; });
  const say = (words, cls) => {
    clearTimeout(timer);
    st.textContent = words;
    st.className = 'st ' + cls;
    if (cls === 'ok') timer = setTimeout(() => { st.textContent = ''; }, 3000);
  };
  return {
    li, ctl, text,
    /* the device's answer to a change: what it noted in brackets, if it is not about the reboot (note:
       the change was a value saved) */
    done(r, words, note) {
      const said = note && !r.reboot && /\(([^()]*)\)\s*$/.exec(r.message || '');
      if (said) say(words + ' · ' + apiText(said[1]), '');
      else say(words, 'ok');
      if (r.pending || pending.size) refreshPending();
    },
    fail(err) { say(describe(err), 'err'); },
  };
}

/* A service's switch; report.done(answer, words) and report.fail(err) say what became of a click. */
function serviceSwitch(s, label, report) {
  const m = SERVICES[s.name] || {};
  const sw = el('button', 'sw');
  sw.setAttribute('role', 'switch');
  sw.setAttribute('aria-checked', String(s.enabled));
  sw.setAttribute('aria-label', label);
  sw.disabled = !isAdmin();
  if (!isAdmin()) sw.title = t('com.usbOnlyHint');
  sw.addEventListener('click', async () => {
    const on = !s.enabled;
    if (m.ask && !await m.ask(on)) return;
    sw.disabled = true;
    try {
      report.done(await api((on ? 'enable=' : 'disable=') + encodeURIComponent(s.name), true), t(on ? 'com.on' : 'com.off'));
      s.enabled = svcOn[s.name] = on;
      sw.setAttribute('aria-checked', String(on));
      renderOpen();
      renderSvcPills();
    } catch (err) {
      report.fail(err);
    }
    sw.disabled = false;
  });
  return sw;
}

function serviceRow(s) {
  const label = tv('feature.' + s.name, s.name);
  const row = configRow(label, tv('feature.' + s.name + ':help', s.description), '' + s.name, 'feature.' + s.name);
  row.ctl.append(serviceSwitch(s, label, row));
  return row.li;
}

/* The switch of a card's one service, in the card's head: the card's title names the service and its text
   explains it. What became of a change shows beside the switch; that it waits for the reboot too, or, with
   data-pill, in the card's state pill (svcPill). */
function headerSwitch(box, s) {
  const label = tv('feature.' + s.name, s.name);
  const wait = el('span', 'st boot'), st = el('span', 'st');
  let timer;
  st.setAttribute('role', 'status');
  const say = (words, cls) => {
    clearTimeout(timer);
    st.textContent = words;
    st.className = 'st ' + cls;
    if (cls === 'ok') timer = setTimeout(() => { st.textContent = ''; }, 3000);
  };
  const report = {
    done(r, words) {
      say(words, 'ok');
      if (r.pending || pending.size) refreshPending();
    },
    fail(err) { say(describe(err), 'err'); },
  };
  if (!('pill' in box.dataset)) waits.set('feature.' + s.name, (on) => { wait.textContent = on ? t('cfg.afterReboot') : ''; });
  box.replaceChildren(wait, st, serviceSwitch(s, label, report));
}

/* "name:device": one name for Bluetooth and AirPlay (bluetooth name, airplay name), one field that sets both.
   While the two differ, both show until a name is saved. */
function nameRow(setting) {
  const ss = ['bluetooth.name', 'airplay.name'].filter((n) => setting.has(n)).map((n) => setting.get(n));
  if (!ss.length) return null;
  const names = ss.map((s) => s.feature + '.' + s.key);
  const row = configRow(t('dev.name'), t('dev.name:help'), names.map((n) => '' + n.replace('.', ' ')).join(', '), names[0]);
  const mark = waits.get(names[0]);
  for (const n of names) waits.set(n, () => mark(names.some((x) => pending.has(x))));
  const node = el('span', 'txt'), input = el('input'), save = el('button', 'pri', t('com.save')), both = el('span', 'meta both');
  Object.assign(input, { type: 'text', autocomplete: 'off', spellcheck: false, maxLength: 48 });
  input.setAttribute('aria-label', t('dev.name'));
  const value = () => input.value.trim();
  const dirty = () => { save.hidden = !value() || ss.every((s) => s.value === value()); };
  const show = () => {
    const vals = ss.map((s) => s.value), differ = new Set(vals).size > 1;
    input.value = differ ? '' : vals[0];
    input.placeholder = differ ? t('dev.nameBoth') : '';
    both.textContent = differ ? t('dev.both', vals) : '';
    both.hidden = !differ;
    dirty();
  };
  const commit = async () => {
    const v = value();
    save.disabled = true;
    try {
      let r;
      for (const s of ss) {
        if (s.value === v) continue;
        r = await api('set=' + encodeURIComponent(s.feature + '.' + s.key), OCTET(v));
        s.value = v;
      }
      if (r) row.done(r, t('com.saved'), true);
    } catch (err) {
      row.fail(err);
      save.disabled = false;
      refreshPending();
      return;                     /* what was typed stays, to be corrected */
    }
    save.disabled = false;
    show();
  };
  input.addEventListener('input', dirty);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !save.hidden) commit();
    else if (e.key === 'Escape') show();
  });
  save.addEventListener('click', commit);
  node.append(input, save);
  row.ctl.append(node);
  row.text.append(both);
  row.li.classList.add('wide');
  show();
  return row.li;
}


let confMaps = null;            /* the last services and settings: { service, setting } by name */

function renderOpen() {
  if (!confMaps) return;
  const { service, setting } = confMaps;
  const on = (n) => service.has('svc:' + n) && service.get('svc:' + n).enabled;
  const any = (n) => setting.has(n + '.listen') && setting.get(n + '.listen').value === 'any';
  const open = [];
  if (on('webui') && any('webui') && (!auth || auth.auth === 'off')) open.push(t('feature.webui'));

  $('sec-open').hidden = !open.length;
  setText('sec-open', t('sec.open', [open.join(', ')]));
}

/* "mode:<service>": the service's switch and its setting "mode" as one choice with Off in front (aux: Off,
   Automatic, TV). Off switches the service off; any other value sets the mode and switches it on. Without
   the settings (not on the USB network) the plain switch shows. */
function modeRow(svc, s) {
  if (!s) return serviceRow(svc);
  const name = s.feature + '.' + s.key, label = tv(name, s.key);
  const row = configRow(label, tv(name + ':help', s.description),
    '' + svc.name + ', ' + s.feature + ' ' + s.key, 'feature.' + svc.name);
  const value = () => svc.enabled ? s.value : 'off';
  let busy = false;
  const control = choiceControl((o) => tv(name + '=' + o, o), ['off', ...s.allowed.split('|')], async (v) => {
    if (busy || v === value()) { control.show(value()); return; }
    busy = true;
    try {
      let r;
      if (v !== 'off' && v !== s.value) {
        r = await api('set=' + encodeURIComponent(name), OCTET(v));
        s.value = v;
      }
      if ((v !== 'off') !== svc.enabled) {
        r = await api((v === 'off' ? 'disable=' : 'enable=') + encodeURIComponent(svc.name), true);
        svc.enabled = v !== 'off';
      }
      row.done(r, t(v === 'off' ? 'com.off' : 'com.saved'), true);
    } catch (err) {
      row.fail(err);
    }
    busy = false;
    control.show(value());
  });
  (control.input || control.node).setAttribute('aria-label', label);
  control.show(value());
  row.ctl.append(control.node);
  return row.li;
}

/* The controls of a setting, by what the firmware allows for it. Each is { node, show(value) }, calls
   commit(value) when the user has chosen, and may ask for a line of its own: always (`line`) or on a
   phone (`wide`). */

function switchControl(commit) {
  const sw = el('button', 'sw');
  sw.setAttribute('role', 'switch');
  const show = (v) => sw.setAttribute('aria-checked', String(v === 'on'));
  sw.addEventListener('click', () => {
    const v = sw.getAttribute('aria-checked') === 'true' ? 'off' : 'on';
    show(v);
    commit(v);
  });
  return { node: sw, show };
}

/* A range; one that spans zero (tone) fills from the middle; an inverted one (m.invert) has the value's other
   end on the right and shows and sends the value as it is. */
function sliderControl(m, lo, hi, commit) {
  const node = el('span', 'sl'), input = el('input'), out = el('output');
  const fmt = m.fmt || ((v) => v + (m.unit ? ' ' + m.unit : ''));
  const sign = m.invert ? -1 : 1, [a, b] = m.invert ? [-hi, -lo] : [lo, hi];
  const zero = a < 0 && !m.invert ? -a / (b - a) * 100 : 0;
  const value = () => String(sign * input.value);
  let timer;
  Object.assign(input, { type: 'range', min: a, max: b, step: m.step || 1 });
  const paint = () => {
    const p = (input.value - a) / (b - a) * 100;
    input.style.setProperty('--a', Math.min(p, zero) + '%');
    input.style.setProperty('--b', Math.max(p, zero) + '%');
    out.textContent = fmt(Number(value()));
  };
  input.addEventListener('input', () => {
    paint();
    if (!m.live) return;
    clearTimeout(timer);
    timer = setTimeout(() => commit(value()), 120);
  });
  input.addEventListener('change', () => {
    clearTimeout(timer);
    commit(value());
  });
  node.append(input, out);
  return { node, input, line: true, show(v) { input.value = sign * v; paint(); } };   /* v itself, should it sit between steps */
}

/* One of a few: buttons side by side while they fit, else a list. label(value): its name. */
function choiceControl(label, opts, commit) {
  if (opts.length > 1 && opts.length <= 4 && opts.every((o) => label(o).length <= 14)) {
    const node = el('span', 'seg');
    node.setAttribute('role', 'radiogroup');
    const show = (v) => {
      [...node.children].forEach((b, i) => b.setAttribute('aria-checked', String(opts[i] === v)));
      rove(node);
    };
    for (const o of opts) {
      const b = el('button', '', label(o));
      b.setAttribute('role', 'radio');
      b.addEventListener('click', () => { show(o); commit(o); });
      node.append(b);
    }
    return { node, show };
  }
  const node = el('select');
  for (const o of opts) node.append(Object.assign(el('option', '', label(o)), { value: o }));
  node.addEventListener('change', () => commit(node.value));
  return { node, input: node, show(v) { node.value = v; } };
}

/* Free text, saved with its button or Enter; a secret is write-only. name: "<feature>.<key>". */
function textControl(s, name, commit) {
  const secret = SECRET.includes(s.allowed);
  const node = el('span', 'txt'), input = el('input'), save = el('button', 'pri', t('com.save'));
  Object.assign(input, { type: secret ? 'password' : 'text', autocomplete: 'off', spellcheck: false,
    maxLength: { CC: 2, ssid: 32, label: 48 }[s.allowed] || 200 });
  if (s.allowed === 'CC') input.classList.add('cc');
  const value = () => s.allowed === 'CC' ? input.value.toUpperCase() : input.value.trim();
  const dirty = () => { save.hidden = !value() || value() === s.value; };
  const show = (v) => {
    input.value = secret ? '' : v;
    input.placeholder = t(secret && v ? 'cfg.setReplace' : 'cfg.unset');
    if (!secret && has(name + ':placeholder')) input.placeholder = t(name + ':placeholder');
    dirty();
  };
  input.addEventListener('input', dirty);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !save.hidden) commit(value());
    else if (e.key === 'Escape') show(s.value);
  });
  save.addEventListener('click', () => commit(value()));
  node.append(input, save);
  return { node, input, wide: true, show, saved: () => show(s.value) };
}

/* The time zone: the common ones by city, the others typed in as a POSIX TZ string. */
function zoneControl(s, commit) {
  const node = el('span', 'txt'), list = el('select'), input = el('input'), save = el('button', 'pri', t('com.save'));
  const known = (v) => ZONES.some((z) => z[0] === v);
  for (const [v, key] of ZONES) list.append(Object.assign(el('option', '', t(key)), { value: v }));
  list.append(Object.assign(el('option', '', t('cfg.other')), { value: '' }));
  Object.assign(input, { type: 'text', maxLength: 48, spellcheck: false, autocomplete: 'off',
    placeholder: 'POSIX TZ: CET-1CEST,M3.5.0,M10.5.0/3' });
  input.setAttribute('aria-label', t('cfg.tzAria'));
  const dirty = () => { save.hidden = input.hidden || !input.value.trim() || input.value.trim() === s.value; };
  const show = (v) => {
    list.value = known(v) ? v : '';
    input.hidden = known(v);
    input.value = known(v) ? '' : v;
    dirty();
  };
  list.addEventListener('change', () => {
    input.hidden = !!list.value;
    input.value = '';
    dirty();
    if (list.value) commit(list.value); else input.focus();
  });
  input.addEventListener('input', dirty);
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !save.hidden) commit(input.value.trim()); });
  save.addEventListener('click', () => commit(input.value.trim()));
  node.append(list, input, save);
  return { node, input: list, wide: true, show, saved: () => show(s.value) };
}

function settingControl(s, name, m, commit) {
  const a = s.allowed;
  if (a === 'on|off') return switchControl(commit);
  if (a === 'tz') return zoneControl(s, commit);
  if (TEXT.includes(a)) return textControl(s, name, commit);
  if (/^\d+-\d+$/.test(a)) return sliderControl(m, Number(a.split('-')[0]), Number(a.split('-')[1]), commit);
  const opts = a.split('|');
  /* whole numbers in a row, as the firmware lists the tone steps: a range as well */
  if (opts.length > 2 && opts.every((o) => /^-?\d+$/.test(o))) return sliderControl(m, Number(opts[0]), Number(opts[opts.length - 1]), commit);
  return choiceControl((o) => tv(name + '=' + o, o), opts, commit);
}

function settingRow(s) {
  const name = s.feature + '.' + s.key, m = SETTINGS[name] || {};
  const label = tv(name, s.feature + ' ' + s.key);
  const row = configRow(label, tv(name + ':help', s.description), '' + s.feature + ' ' + s.key, name);
  const undo = iconButton('undo', t('cfg.reset'), 'ghost reset');
  let busy = false, next = null;
  const mark = () => {
    undo.classList.toggle('off', s.value === s.default);
    applyWhen();
  };
  /* One change at a time; of those made meanwhile only the last is sent. */
  const commit = async (value) => {
    if (busy) { next = value; return; }
    if (value === s.value) return;
    if (m.ask && !await m.ask(value)) { control.show(s.value); return; }
    busy = true;
    try {
      row.done(await api('set=' + encodeURIComponent(name), OCTET(value)), t('com.saved'), true);
      s.value = SECRET.includes(s.allowed) ? '(set)' : value;
      if (control.saved) control.saved();
      renderOpen();
    } catch (err) {
      row.fail(err);
      if (next == null && !control.saved) control.show(s.value);   /* what was typed stays, to be corrected */
    }
    busy = false;
    mark();
    if (next != null) {
      value = next;
      next = null;
      commit(value);
    }
  };
  const control = settingControl(s, name, m, commit);
  const reset = async () => {
    if (s.value === s.default) return;
    undo.disabled = true;
    try {
      row.done(await api('unset=' + encodeURIComponent(name), true), t('cfg.default'));
      s.value = s.default;
      control.show(s.value);
    } catch (err) {
      row.fail(err);
    }
    undo.disabled = false;
    mark();
  };
  undo.addEventListener('click', reset);
  (control.input || control.node).setAttribute('aria-label', label);
  control.show(s.value);
  if (control.line) {
    row.li.classList.add('line');
    row.li.insertBefore(undo, row.ctl);
  } else {
    row.ctl.append(undo);
  }
  row.ctl.append(control.node);
  if (control.wide) row.li.classList.add('wide');
  rows.set(name, { s, m, li: row.li, reset });
  mark();
  return row.li;
}


/* Settings that only make sense with another one's value (the German voice with German) hide otherwise. */
function applyWhen() {
  const value = (name) => rows.has(name) ? rows.get(name).s.value : null;
  for (const r of rows.values()) if (r.m.when) r.li.hidden = !r.m.when(value);

}

function renderConfig(services, settings) {
  const service = new Map(services.map((s) => ['svc:' + s.name, s]));
  const setting = new Map(settings.map((s) => [s.feature + '.' + s.key, s]));
  const placed = new Set(NOT_LISTED);
  confMaps = { service, setting };
  svcOn = Object.fromEntries(services.map((s) => [s.name, s.enabled]));
  if (settings.length) conf = Object.fromEntries(settings.map((s) => [s.feature + '.' + s.key, s.value]));
  rows.clear();
  waits.clear();
  for (const box of document.querySelectorAll('[data-switch]')) {
    const s = service.get('svc:' + box.dataset.switch);
    if (s) headerSwitch(box, s); else box.replaceChildren();
    placed.add('svc:' + box.dataset.switch);
  }
  for (const list of document.querySelectorAll('[data-rows]')) {
    const names = list.dataset.rows.split(' ');
    const mode = (n) => service.get('svc:' + n.slice(5)) && modeRow(service.get('svc:' + n.slice(5)), setting.get(n.slice(5) + '.mode'));
    list.replaceChildren(...names.map((n) => n === 'name:device' ? nameRow(setting) : n.startsWith('mode:') ? mode(n)
      : service.has(n) ? serviceRow(service.get(n)) : setting.has(n) ? settingRow(setting.get(n)) : null).filter(Boolean));
    for (const n of names) placed.add(n);
    for (const n of names) if (n.startsWith('mode:')) placed.add('svc:' + n.slice(5)).add(n.slice(5) + '.mode');
  }
  /* the rest, by category */
  const rest = new Map();
  const add = (feature, li) => {
    const home = HOME[feature] || 'system';
    rest.set(home, [...(rest.get(home) || []), li]);
  };
  for (const [n, s] of service) if (!placed.has(n)) add(s.name, serviceRow(s));
  for (const [n, s] of setting) if (!placed.has(n)) add(s.feature, settingRow(s));
  for (const card of document.querySelectorAll('[data-more]')) {
    const list = rest.get(card.dataset.more) || [];
    card.querySelector('.rows').replaceChildren(...list);
    card.hidden = !list.length;
  }
  for (const card of document.querySelectorAll('[data-optional]')) card.hidden = !card.querySelector('[data-rows] > li, [data-switch] > .sw');

  applyWhen();
  renderPending();
  renderOpen();

}

/* Services are reported to everyone, settings to the USB network only: elsewhere the switches show, disabled. */
async function refreshConfig() {
  let services, settings = [];
  try {
    services = (await api('services')).services;
    if (isAdmin()) settings = (await api('settings')).settings;
  } catch (err) {
    if (err instanceof ApiError) toast(describe(err));   /* an unreachable device is the banner's to report */
    return;
  }
  renderConfig(services, settings);
}

function initServices() {
  $('pending-reboot').addEventListener('click', reboot);
  $('reboot').addEventListener('click', reboot);
  $('eq-flat').addEventListener('click', async () => {
    await resetSpeakerTuning();
  });

  $('data-export').addEventListener('click', exportData);
  $('data-pick').addEventListener('click', () => $('data-import').click());
  $('data-import').addEventListener('change', (e) => {
    const file = e.target.files[0];
    e.target.value = '';
    if (file) importData(file);
  });
}
let exportData, importData;
const VOICE_MS = 400;           /* each poll costs a CGI run with a few forks (login, admin check) */
const BEAMS = 12;
const BEAM_R0 = 55, BEAM_R1 = 93;      /* the tiles around the speaker: inner and outer radius */
const BEAM_GAP = 1.8;           /* degrees between two tiles */
const NOISE_MARGIN = 1.5;       /* dB a direction must stand out over the median of all twelve to show */
const SNR_SPAN = 14;            /* dB above that for a full tile */
const WAKE_SHOW_S = 3;          /* the ring after a wake word with nothing said after it */
const THINK_MAX_S = 20;         /* Stop the indicator if the voice service stops responding. */
const BEAM_BUTTONS = [[210, 'vc.near.down'], [300, 'vc.near.mic'], [30, 'vc.near.up'], [120, 'vc.near.action']];
const REDUCED = matchMedia('(prefers-reduced-motion: reduce)');
const beamTiles = [];           /* per direction: its tile, the level in it, the level's edge, its two sides in degrees */
let beamOutline, voiceMark, voiceWedge, voiceDot, voiceHalo;
let wakeLeds = [];              /* the Voice drawing's LEDs: [light, glow] */
let voice = null;               /* the last "voice" answer */
let beamShown = new Array(BEAMS).fill(0), voiceDir = null, voiceAlpha = 0, beamFrame = 0, beamLast = 0, ariaAt = 0;
/* the light ring as the light ring shows the assistant: mode '', 'wake' (listening), 'think' or 'speak' */
const wakeRing = { mode: '', led: 1, since: 0, speech: false, answer: null, level: new Array(BEAMS).fill(0) };
let wakeLast;                   /* wake.last of the last answer (undefined before the first): a change is a new wake word */
let sttPrev = 'idle';
let spoken = 0;                 /* "seq" of the newest utterance in the history */
let timersShown = '';

/* Voice counts degrees clockwise from microphone 0, seen from above. In the drawing 210 degrees is
   the top (Volume down), 300 the right (microphone button), 30 the bottom (Volume up), 120 the left
   (Action): the same turn as the LED ring, whose LED 1 sits at Volume down. */
function beamPoint(deg, r) {
  const a = (deg - (sl1Speaker ? 0 : 180)) * Math.PI / 180;
  return [r * Math.sin(a), -r * Math.cos(a)];
}

const f2 = (n) => n.toFixed(2);

/* A tile: from direction d0 to d1, between the radii r0 and r1. */
function beamSector(d0, d1, r0, r1) {
  const [a, b] = beamPoint(d0, r1), [c, d] = beamPoint(d1, r1), [e, g] = beamPoint(d1, r0), [h, k] = beamPoint(d0, r0);
  return 'M' + f2(a) + ' ' + f2(b) + 'A' + r1 + ' ' + r1 + ' 0 0 1 ' + f2(c) + ' ' + f2(d) +
    'L' + f2(e) + ' ' + f2(g) + 'A' + r0 + ' ' + r0 + ' 0 0 0 ' + f2(h) + ' ' + f2(k) + 'Z';
}

function beamArc(d0, d1, r) {
  const [a, b] = beamPoint(d0, r), [c, d] = beamPoint(d1, r);
  return 'M' + f2(a) + ' ' + f2(b) + 'A' + r + ' ' + r + ' 0 0 1 ' + f2(c) + ' ' + f2(d);
}

const angDist = (a, b) => Math.abs(((a - b) % 360 + 540) % 360 - 180);
const nearButton = (deg) => BEAM_BUTTONS.reduce((x, y) => angDist(deg, y[0]) < angDist(deg, x[0]) ? y : x)[1];

function initVoice() {
  const s = $('beams');
  s.appendChild(svg('defs', {})).innerHTML =
    '<radialGradient id="beam-wedge" cx="0" cy="0" r="100" gradientUnits="userSpaceOnUse">' +
    '<stop offset=".55" style="stop-color: var(--voice); stop-opacity: 0"/><stop offset=".99" style="stop-color: var(--voice); stop-opacity: .34"/></radialGradient>' +
    '<filter id="beam-soft" x="-30%" y="-30%" width="160%" height="160%"><feGaussianBlur stdDeviation="2.2" result="b"/>' +
    '<feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge></filter>';
  for (let b = 0; b < BEAMS; b++) {
    const axis = b * 30 + (sl1Speaker ? 0 : 15);
    const d0 = axis - 15 + BEAM_GAP / 2, d1 = axis + 15 - BEAM_GAP / 2;
    const bg = s.appendChild(svg('path', { class: 'bt-bg', d: beamSector(d0, d1, BEAM_R0, BEAM_R1) }));
    bg.appendChild(svg('title', {}));
    beamTiles.push({ bg, lv: s.appendChild(svg('path', { class: 'bt-lv' })), cap: s.appendChild(svg('path', { class: 'bt-cap' })), d0, d1 });
  }
  beamOutline = s.appendChild(svg('path', { class: 'bt-beam' }));
  /* the voice: a soft wedge across the tiles, a dot outside them */
  voiceMark = s.appendChild(svg('g', { opacity: 0 }));
  voiceWedge = voiceMark.appendChild(svg('path', { class: 'bt-wedge' }));
  voiceHalo = voiceMark.appendChild(svg('circle', { class: 'bt-voice', r: 6.5, opacity: 0.22 }));
  voiceDot = voiceMark.appendChild(svg('circle', { class: 'bt-voice', r: 3.4 }));
  wakeLeds = speakerTop(s, 0.98);

}

function fmtAgo(s) {
  if (s == null) return '';
  return s < 2 ? t('ago.now') : s < 90 ? t('ago.s', [Math.floor(s)]) : s < 5400 ? t('ago.min', [Math.round(s / 60)]) : t('ago.h', [Math.round(s / 3600)]);
}

/* How far each direction stands out. Room noise and reverberation reach every beam alike, so the median of
   the twelve is the floor: only a direction clearly above it fills its tile, and a room that is simply loud
   stays calm. Without "snr" the levels do the same. */
function beamFracs(v) {
  const vals = (v && (v.snr || v.level)) || [];
  const none = new Array(BEAMS).fill(0);
  if (vals.length !== BEAMS) return none;
  const x = vals.map((a) => a ?? -Infinity), s = [...x].sort((a, b) => a - b), med = (s[5] + s[6]) / 2;
  if (!Number.isFinite(med)) return none;
  const floor = (v.snr ? Math.max(0, med) : med) + NOISE_MARGIN;
  return x.map((a) => Math.pow(Math.min(1, Math.max(0, (a - floor) / SNR_SPAN)), 0.8));
}

/* As the light ring shows the assistant: a wake word lights the LED towards the voice and, at a fifth, its
   neighbours; that stays while recognition listens, pulses while the answer is worked out and holds while
   it is spoken. The device's own steps are not in the answer, so they are read from stt, tts and the
   assistant's last answer. */
function wakeState(d) {
  const now = performance.now() / 1000, stt = d.stt ? d.stt.state : 'idle', tts = d.tts ? d.tts.state : 'idle';
  const w = d.wake, a = d.assistant, last = w && w.last != null ? w.last : null;
  if (wakeLast !== undefined && last != null && last !== wakeLast) {
    Object.assign(wakeRing, { mode: 'wake', since: now, speech: false, answer: a && a.last ? a.last.seq : null,
      led: ((Math.round(((w.angle || 0) - 210) / 30) % BEAMS) + BEAMS) % BEAMS + 1 });
  }
  wakeLast = last;
  const listening = stt === 'listening' || stt === 'decoding';
  if (stt === 'decoding') wakeRing.speech = true;
  if (wakeRing.mode === 'wake' && !listening && now - wakeRing.since > 0.4) {
    if (tts === 'speaking') wakeRing.mode = 'speak';
    else if (wakeRing.speech && (sttPrev === 'listening' || sttPrev === 'decoding')) Object.assign(wakeRing, { mode: 'think', since: now });
    else if (now - wakeRing.since > WAKE_SHOW_S) wakeRing.mode = '';
  }
  if (wakeRing.mode === 'think') {
    const answered = a && a.last && a.last.seq !== wakeRing.answer;
    if (tts === 'speaking') wakeRing.mode = 'speak';
    else if ((answered && now - wakeRing.since > 1.5) || now - wakeRing.since > THINK_MAX_S) wakeRing.mode = '';
  }
  if (wakeRing.mode === 'speak' && tts !== 'speaking') wakeRing.mode = '';
  sttPrev = stt;
}

/* One frame while Voice shows: the tiles ease towards the last answer, the voice's mark glides the shorter
   way round, the ring follows wakeRing. With reduced motion every value jumps and nothing pulses. */
function drawBeams(ts) {
  const now = ts / 1000, dt = beamLast ? Math.min(0.2, now - beamLast) : 1;
  beamLast = now;
  const snap = REDUCED.matches, ease = (tau) => snap ? 1 : 1 - Math.exp(-dt / tau);
  const target = beamFracs(voice);
  beamShown = beamShown.map((s, b) => s + (target[b] - s) * ease(0.16));
  beamTiles.forEach((tile, b) => {
    const fr = beamShown[b], r = BEAM_R0 + fr * (BEAM_R1 - BEAM_R0);
    tile.lv.setAttribute('d', fr > 0.01 ? beamSector(tile.d0, tile.d1, BEAM_R0, r) : '');
    tile.lv.setAttribute('opacity', (0.28 + 0.72 * fr).toFixed(3));
    tile.cap.setAttribute('d', fr > 0.04 ? beamArc(tile.d0 + 0.6, tile.d1 - 0.6, r) : '');
    tile.cap.setAttribute('opacity', Math.min(1, fr * 3).toFixed(3));
  });
  const beam = voice && voice.beam != null ? voice.beam : null;
  beamOutline.setAttribute('d', beam == null ? ''
    : beamSector(beam * 30 - 15 + BEAM_GAP / 2 - 0.3, beam * 30 + 15 - BEAM_GAP / 2 + 0.3, BEAM_R0 - 1, BEAM_R1 + 1));
  const doa = voice && voice.doa != null ? voice.doa : null;
  if (doa != null) voiceDir = voiceDir == null || snap ? doa : voiceDir + (((doa - voiceDir) % 360 + 540) % 360 - 180) * ease(0.12);
  voiceAlpha += ((doa != null ? 1 : 0) - voiceAlpha) * ease(0.25);
  if (voiceDir != null) {
    voiceWedge.setAttribute('d', beamSector(voiceDir - 7, voiceDir + 7, BEAM_R0, BEAM_R1 + 6));
    const [x, y] = beamPoint(voiceDir, BEAM_R1 + 9);
    for (const c of [voiceDot, voiceHalo]) { c.setAttribute('cx', f2(x)); c.setAttribute('cy', f2(y)); }
  }
  voiceMark.setAttribute('opacity', voiceAlpha.toFixed(3));
  /* the ring: breathing between 100 and 30 % in 1.2 s while the answer is worked out */
  let peak = wakeRing.mode ? 1 : 0;
  if (wakeRing.mode === 'think' && !snap) peak = 0.3 + 0.7 * Math.abs((((now - wakeRing.since) % 1.2) / 1.2) * 2 - 1);
  wakeLeds.forEach(([seg, glow], i) => {
    const off = ((i + 1 - wakeRing.led) % BEAMS + BEAMS) % BEAMS;
    const goal = !sl1Speaker ? (wakeRing.targets?.[i] ?? 0) : !wakeRing.mode ? 0 : off === 0 ? peak : off === 1 || off === BEAMS - 1 ? peak / 5 : 0;
    const cur = wakeRing.level[i];
    wakeRing.level[i] = goal >= cur ? goal : cur + (goal - cur) * ease(0.35);   /* on at once, off with a short fade */
    const alpha = Math.pow(wakeRing.level[i], 0.45);                             /* as renderRing */
    seg.setAttribute('opacity', alpha.toFixed(3));
    glow.setAttribute('opacity', (alpha * 0.8).toFixed(3));
  });
  beamFrame = view === 'voice' && !document.hidden ? requestAnimationFrame(drawBeams) : 0;
  if (!beamFrame) beamLast = 0;
}

function startBeams() {
  if (!beamFrame) beamFrame = requestAnimationFrame(drawBeams);
}

/* What the microphones hear: the state, what is being said, the direction and its level, the wake word. */
function renderVoice(d) {
  const v = d.voice, w = d.wake, stt = d.stt ? d.stt.state : '', tts = d.tts ? d.tts.state : '';
  voice = v;
  wakeState(d);
  const m = wakeRing.mode;
  const [state, cls] = !v ? ['com.off', ''] : m === 'think' ? ['vc.thinking', 'live'] : m === 'speak' || tts === 'speaking' ? ['vc.speaking', 'live']
    : m === 'wake' || stt === 'listening' || stt === 'decoding' ? ['vc.listening', 'live'] : ['vc.ready', 'on'];
  setPill('vc-state', t(state), cls);
  /* nothing listens: the service is off, or on and waiting for the reboot (which the hint then offers), or on
     and not running */
  const waits = pending.has('feature.voice');
  setText('vc-hint', t(v ? 'vc.hint' : svcOn.voice === false ? 'vc.nothing' : waits ? 'vc.nothingBoot' : 'vc.nothingDown'));
  $('vc-hint-bar').hidden = !!v || !waits;
  setText('vc-said', stt === 'decoding' && d.stt.partial ? t('vc.quote', [d.stt.partial + '…'])
    : m && wakeRing.speech && d.stt && d.stt.final ? t('vc.quote', [d.stt.final]) : '');
  const dir = v ? (v.doa != null ? v.doa : v.angle) : null;
  const where = dir == null ? DASH : t('vc.dirNear', [dir, t(nearButton(dir))]);
  setText('vc-beam', v && v.fixed ? t('vc.fixed', [where]) : where);
  const snr = v && v.snr;
  setText('vc-snr', snr && v.beam != null && snr[v.beam] != null ? fix(snr[v.beam], 1) + ' dB' : DASH);
  const last = w && w.last != null ? w.last : null, up = deviceUptime();
  setText('vc-wake', last == null ? t('vc.notHeard')
    : t('vc.heard', [fmtAgo(up == null ? null : Math.max(0, up - last))]).trim() + (w.count > 1 ? ' · ' + t('vc.times', [w.count]) : ''));
  const vals = (v && (v.snr || v.level)) || [];
  beamTiles.forEach((tile, b) => {
    tile.bg.firstChild.textContent = b * 30 + '°' + (vals[b] == null ? '' : ': ' + fix(vals[b], 1) + ' dB');
  });

  /* what a screen reader gets, at most once a second */
  const now = performance.now();
  if (now - ariaAt >= 1000) {
    ariaAt = now;
    const loud = snr ? snr.indexOf(Math.max(...snr)) : -1;
    $('beams').setAttribute('aria-label', !v ? t('vc.ariaOff') : [
      dir != null ? t('vc.ariaVoice', [dir, t(nearButton(dir))]) : '',
      loud >= 0 ? t('vc.ariaLoud', [loud * 30, fix(snr[loud], 1)]) : '',
      v.angle != null ? t('vc.ariaBeam', [v.angle]) : '',
      m ? t('vc.ariaRing') : ''].filter(Boolean).join(' '));
  }
  startBeams();
}

async function refreshVoice() {
  let d;
  try { d = await api('voice'); } catch (err) { return; }
  renderVoice(d);

}

function showVoice() {
  $('vc-listen').hidden = !isAdmin();
  if (isAdmin()) refreshVoice();
}


const SETUP = {
  welcome: { title: 'wz.welcome' },
  auth: { title: 'wz.auth', skip: true, ready: () => !wzAuth.problem(), why: () => wzAuth.problem(),
    apply: () => wzAuth.save(), dirty: () => wzAuth.changed() },

  wifi: { title: 'nav.wifi', skip: true, ready: () => !!wifi && (wifi.state === 'connected' || !!wifi.configured), why: () => t('wz.whyWifi') },
  name: { title: 'wz.name', skip: true, ready: () => !!$('wz-name').value.trim(), why: () => t('wz.whyName'), apply: saveName,
    dirty: () => DEVICE_NAMES.some((n) => n in conf && conf[n] !== $('wz-name').value.trim()) },

  done: { title: 'wz.done', apply: finishSetup },
};
const SETUP_STEPS = Object.keys(SETUP);
let setupStep = 0;

let wifi = null;                /* the last ?network answer's wifi */
let conf = {};                  /* settings as the device holds them, by "feature.key" */
let confLoaded = false;         /* conf came from the device on this opening; nothing is saved otherwise */

const DEVICE_NAMES = ['bluetooth.name', 'airplay.name'];   /* one name for both */


async function saveSetting(name, value) {
  if (!confLoaded || conf[name] === value) return true;
  if (!await command('set=' + name, OCTET(value))) return false;
  conf[name] = value;
  refreshPending();
  return true;
}

/* The name for Bluetooth and AirPlay alike */
async function saveName() {
  const v = $('wz-name').value.trim();
  for (const n of DEVICE_NAMES) if (n in conf && !await saveSetting(n, v)) return false;
  return true;
}


function statusRow(name, info, pill, cls) {
  const li = el('li');
  li.append(stack(name, info), el('span', 'pill ' + (cls || ''), pill));
  return li;
}


function renderSetupWifi() {
  if (!wifi) return;
  const up = wifi.state === 'connected';
  setPill('wz-wifi-state', t(up ? 'wf.connected' : wifi.state === 'absent' ? 'wf.unavailable' : 'wf.notConnected'), up ? 'on' : '');
  setText('wz-wifi-now', up ? t('wz.wifiNow', [wifi.ssid]) :
    wifi.configured ? t('wz.wifiSaved', [wifi.configured]) : t('wz.wifiNone'));
  renderSetupNav();
}

function openSetupWifiForm(ssid, li) { placeJoinForm($('wz-wifi-form'), $('wz-wifi-list'), $('wz-wifi-ssid'), $('wz-wifi-pass'), ssid, li); }

let renderSummary;
function renderSetupNav() {
  const step = SETUP[SETUP_STEPS[setupStep]];
  const ready = !step.ready || step.ready();
  const last = setupStep === SETUP_STEPS.length - 1;
  $('wz-back').hidden = setupStep === 0;
  $('wz-next').disabled = !ready;
  $('wz-next').textContent = t(last ? 'wz.finish' : step.dirty && step.dirty() ? 'wz.saveNext' : 'wz.next');
  $('wz-skip').hidden = !step.skip;
  setText('wz-why', ready || !step.why ? '' : step.why());
  if (SETUP_STEPS[setupStep] === 'done') renderSummary();
}

function showSetupStep(i) {
  setupStep = Math.min(SETUP_STEPS.length - 1, Math.max(0, i));
  const name = SETUP_STEPS[setupStep];
  for (const s of document.querySelectorAll('#view-setup > .card > .wz-step')) s.hidden = s.dataset.step !== name;
  [...$('wz-dots').children].forEach((d, n) => { d.className = n < setupStep ? 'past' : n === setupStep ? 'now' : ''; });
  setText('wz-count', t('wz.step', [setupStep + 1, SETUP_STEPS.length, t(SETUP[name].title)]));
  if (name === 'wifi') refreshNetwork();

  renderSetupNav();
  scrollTo(0, 0);
}

async function finishSetup() {

  location.hash = 'overview';
  return false;
}

/* Opened by the hash "#setup": from the first step, with what the device holds now. */
async function openSetup() {
  showSetupStep(0);

  refreshNetwork();
  refreshAuth();

  confLoaded = false;
  try {
    const [s, v] = await Promise.all([api('settings'), api('services')]);
    conf = Object.fromEntries(s.settings.map((x) => [x.feature + '.' + x.key, x.value]));

    svcOn = Object.fromEntries(v.services.map((x) => [x.name, x.enabled]));
    confLoaded = true;
  } catch (err) {
    toast(describe(err));
    return;
  }
  /* the name: one for Bluetooth and AirPlay; while they differ, both show */
  const names = DEVICE_NAMES.filter((n) => n in conf).map((n) => conf[n]);
  const differ = new Set(names).size > 1;
  $('wz-name').value = differ ? '' : names[0] || '';
  $('wz-name-both').hidden = !differ;
  if (differ) setText('wz-name-both', t('dev.both', names));

  renderSetupNav();
}

/* The setup opens by itself until it was finished once, for clients that may run it (USB network). */
function checkFirstRun() {
  if (auth && !auth.done && auth.admin) location.hash = 'setup';
}

/* ---------- login ---------- */

const speakerOS = document.body.hasAttribute("data-speaker-os");
let auth = null;                /* the last ?setup answer: done, admin, auth, auth_kind, need_login, logged_in, listen */
let loginShown = false;         /* only the login form shows, and nothing polls */
let loginTimer;
let wzAuth, sysAuth;            /* the login's form in the setup and under Security */

function authOn() { return !!auth && auth.auth !== 'off'; }

function fmtWait(s) { return s >= 60 ? t('wait.min', [Math.ceil(s / 60)]) : t('wait.s', [s]); }

async function loadAuth() {
  try { auth = await api('setup'); } catch (err) { /* the polls report an unreachable device */ }
}

/* The device asks for the login: from here on the page is the form alone, until it reloads logged in.
   Asked again first: a poll answered while the login was being changed here may be stale. */
async function showLogin() {
  if (loginShown) return;
  await loadAuth();
  if (auth && !(auth.need_login && !auth.logged_in)) return;
  if (loginShown) return;
  loginShown = true;
  document.body.classList.add('login');
  $('login').hidden = false;
  setLoginLabel();
  $('login-cred').focus();
}

/* What the form asks for: PIN or password once one is set, else (a login with nothing set) either. */
function setLoginLabel() {
  const pin = authOn() && auth.auth_kind === 'pin';
  setText('login-label', authOn() ? t(pin ? 'login.pin' : 'login.password') : t('login.cred'));
  $('login-cred').inputMode = pin ? 'numeric' : 'text';
}

/* What the device said to a wrong PIN, and the pause it enforces counted down. */
function loginFailed(err) {
  const until = Date.now() + (err.wait || 0) * 1000;
  clearInterval(loginTimer);
  const tick = () => {
    const left = Math.ceil((until - Date.now()) / 1000);
    $('login-go').disabled = left > 0;
    setText('login-msg', left > 0 ? t('login.retry', [describe(err), fmtWait(left)]) : describe(err));
    if (left <= 0) clearInterval(loginTimer);
  };
  $('login-msg').hidden = false;
  if (err.wait) loginTimer = setInterval(tick, 1000);
  tick();
}

/* The login's settings as a form, in `box`: the scope, PIN or password, the new one twice, and the current
   one where the device will ask for it (one is set and this browser is not logged in). */
function authForm(box, onChange) {
  box.append($('auth-fields').content.cloneNode(true));
  for (const input of box.querySelectorAll('input[type=password]')) addReveal(input);
  const f = (name) => box.querySelector('[data-f="' + name + '"]');
  const needCurrent = () => !speakerOS && authOn() && !auth.logged_in;
  const form = {
    /* what the device holds; whatever was typed is dropped */
    load(scope) {
      f('scope').value = authOn() ? auth.auth : scope;
      f('kind').value = (!speakerOS && authOn() && auth.auth_kind) || 'pin';
      for (const n of ['new', 'again', 'cur']) f(n).value = '';
      form.render();
    },
    render() {
      const off = f('scope').value === 'off', pin = f('kind').value === 'pin';
      const keep = authOn() && f('kind').value === auth.auth_kind;   /* left empty, the current one stays */
      f('warn-off').hidden = !off;
      f('cred').hidden = off;
      f('warn-pin').hidden = !pin || !auth || auth.listen !== 'any';
      setIn('new-label', t(keep ? (pin ? 'auth.newPin' : 'auth.newPassword') : pin ? 'auth.pin' : 'auth.password'));
      f('new').placeholder = keep ? t('auth.unchanged') : '';
      f('rule').textContent = t(pin ? 'auth.pinRule' : 'auth.passwordRule');
      f('new').inputMode = f('again').inputMode = pin ? 'numeric' : 'text';
      f('cur-row').hidden = !needCurrent();
      if (authOn()) setIn('cur-label', t(auth.auth_kind === 'pin' ? 'auth.curPin' : 'auth.curPassword'));
      f('cur').inputMode = authOn() && auth.auth_kind === 'pin' ? 'numeric' : 'text';
      onChange();
    },
    changed: () => f('scope').value !== (auth ? auth.auth : 'off') || (f('scope').value !== 'off' && !!f('new').value),
    /* why it cannot be saved as it is, or '' if it can */
    problem() {
      const v = f('new').value, pin = f('kind').value === 'pin';
      if (needCurrent() && form.changed() && !f('cur').value) return t(auth.auth_kind === 'pin' ? 'auth.needCurPin' : 'auth.needCurPassword');
      if (f('scope').value === 'off') return '';
      if (!v) return authOn() && f('kind').value === auth.auth_kind ? '' : t(pin ? 'auth.needPin' : 'auth.needPassword');
      if (pin && (!/^\d{6,64}$/.test(v) || (speakerOS && v.length > 12))) return t('auth.pinRule');
      if (!pin && !/^[ -~]{10,128}$/.test(v)) return t('auth.passwordRule');
      return v === f('again').value ? '' : f('again').value ? t('auth.differ') : t('auth.needAgain');
    },
    /* resolves to false if the device refused */
    async save() {
      if (!form.changed()) return true;
      const off = f('scope').value === 'off';
      try {
        await api('auth_set', OCTET([f('scope').value, f('kind').value, f('cur').value, off ? '' : f('new').value].join('\n')));
      } catch (err) {
        toast(err.wait ? t('login.retry', [describe(err), fmtWait(err.wait)]) : describe(err));
        return false;
      }
      await refreshAuth();
      return true;
    },
  };
  const setIn = (name, text) => { f(name).textContent = text; };
  box.addEventListener('input', form.render);
  return form;
}

/* Save under Security, and while it cannot be pressed, why */
function renderAuthCard() {
  const changed = sysAuth.changed(), p = sysAuth.problem();
  $('auth-save').disabled = !changed || !!p;
  setText('auth-problem', !changed ? t('auth.nothing') : p);
}

function renderAuthStep() {
  if (view === 'setup') renderSetupNav();
}

/* A password field with a button that shows what was typed (and hides it again) */
function addReveal(input) {
  const wrap = el('span', 'pw'), btn = iconButton('eye', t('pw.show'), 'ghost reveal');
  btn.type = 'button';
  btn.dataset.i18nAria = btn.dataset.i18nTitle = 'pw.show';
  btn.setAttribute('aria-pressed', 'false');
  input.replaceWith(wrap);
  wrap.append(input, btn);
  btn.addEventListener('click', () => {
    const show = input.type === 'password';
    input.type = show ? 'text' : 'password';
    setIcon(btn, show ? 'eye-off' : 'eye');
    btn.setAttribute('aria-pressed', String(show));
  });
}

/* The login as the device holds it, into both forms, the pills and the log-out button. */
async function refreshAuth() {
  await loadAuth();
  if (!auth) return;
  wzAuth.load(speakerOS ? 'off' : 'all');
  sysAuth.load('off');
  for (const id of ['auth-state', 'wz-auth-state']) setPill(id, t('scope.' + auth.auth), authOn() ? 'on' : '');
  $('auth-box').hidden = !auth.admin;
  $('auth-msg').hidden = auth.admin;
  $('logout').hidden = !auth.logged_in;
  renderOpen();
  applyAdmin();
}

function initLogin() {
  for (const id of ['login-cred', 'wifi-pass-in', 'wz-wifi-pass']) addReveal($(id));
  wzAuth = authForm($('wz-auth-form'), renderAuthStep);
  sysAuth = authForm($('auth-form'), renderAuthCard);
  $('auth-save').addEventListener('click', async () => {
    $('auth-save').disabled = true;
    if (await sysAuth.save()) toast(t('com.saved'), true);
    renderAuthCard();
  });
  $('logout').addEventListener('click', async () => {
    if (await command('logout')) location.reload();
  });
  $('login-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    $('login-go').disabled = true;
    try {
      await api('login', OCTET($('login-cred').value));
      location.reload();
    } catch (err) {
      $('login-cred').value = '';
      loginFailed(err);
      $('login-cred').focus();
    }
  });
}

function initSetup() {
  $('wz-dots').replaceChildren(...SETUP_STEPS.map(() => el('li')));
  $('wz-later').addEventListener('click', () => { location.hash = 'overview'; });
  $('wz-back').addEventListener('click', () => showSetupStep(setupStep - 1));
  $('wz-skip').addEventListener('click', () => showSetupStep(setupStep + 1));
  $('wz-next').addEventListener('click', async () => {
    const step = SETUP[SETUP_STEPS[setupStep]];
    $('wz-next').disabled = true;
    const ok = !step.apply || await step.apply();
    if (ok) showSetupStep(setupStep + 1);
    else if (view === 'setup') renderSetupNav();

  });

  $('wz-reboot-now').addEventListener('click', reboot);

  $('wz-name').addEventListener('input', renderSetupNav);
  $('wz-wifi-scan').addEventListener('click', () => scanWifi($('wz-wifi-scan'), $('wz-wifi-list'), openSetupWifiForm, $('wz-wifi-form')));
  $('wz-wifi-other').addEventListener('click', () => openSetupWifiForm(''));
  $('wz-wifi-cancel').addEventListener('click', () => {
    $('wz-wifi-form').hidden = true;
    $('wz-wifi-pass').value = '';
  });
  $('wz-wifi-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const ssid = $('wz-wifi-ssid').value, pass = $('wz-wifi-pass').value;
    if (/[\r\n]/.test(ssid + pass)) return toast(t('wf.lineBreaks'));
    const btn = e.submitter;
    if (btn) btn.disabled = true;
    const ok = await command('wifi_connect', OCTET(ssid + '\n' + pass), 15000);
    if (btn) btn.disabled = false;
    if (!ok) return;
    $('wz-wifi-pass').value = '';
    $('wz-wifi-form').hidden = true;
    $('wz-wifi-list').before($('wz-wifi-form'));
    $('wz-wifi-list').replaceChildren();
    toast(t('wf.joining', [ssid]), true);
    refreshNetwork();
  });
}

/* ---------- debug ---------- */

const LOG_MS = 5000;
const DEBUG_TABS = ['log', 'procs', 'sysinfo', 'hw'];
let debugTab = 'log';
let logText = '';

/* Keep following the end unless the reader has scrolled up. */
function renderLog() {
  const f = $('log-filter').value.toLowerCase();
  const pre = $('log');
  const atEnd = !pre.dataset.shown || pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 20;
  pre.textContent = f ? logText.split('\n').filter((l) => l.toLowerCase().includes(f)).join('\n') : logText;
  if (atEnd) pre.scrollTop = pre.scrollHeight;
  pre.dataset.shown = '1';
}

async function refreshLog() {
  try {
    const d = await api('log=' + $('log-src').value, null, 15000);
    logText = d.text ?? t('dbg.noPrevious');
    renderLog();
  } catch (err) {
    $('log').textContent = describe(err);
  }
}

async function refreshText(query, id) {
  try {
    $(id).textContent = (await api(query, null, 10000)).text;
  } catch (err) {
    $(id).textContent = describe(err);
  }
}

function saveText(name, text) {
  const a = el('a');
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

function showDebugTab(name) {
  debugTab = name;
  for (const b of $('debug-tabs').children) b.setAttribute('aria-selected', String(b.dataset.tab === name));
  rove($('debug-tabs'));
  for (const t of DEBUG_TABS) $('tab-' + t).hidden = t !== name;
  if (name === 'log') {
    $('log').dataset.shown = '';
    renderLog();
  }
}

function initDebug() {
  for (const b of $('debug-tabs').children) b.addEventListener('click', () => showDebugTab(b.dataset.tab));
  $('log-refresh').addEventListener('click', refreshLog);
  $('log-src').addEventListener('change', () => {
    $('log').dataset.shown = '';
    refreshLog();
  });
  $('log-filter').addEventListener('input', renderLog);
  $('log-save').addEventListener('click', () =>
    saveText($('log-src').value === 'previous' ? 'kernel-log-previous.txt' : 'kernel-log.txt', logText));
  $('procs-refresh').addEventListener('click', () => refreshText('procs', 'procs'));
  $('sysinfo-refresh').addEventListener('click', () => refreshText('system', 'sysinfo'));
}

/* ---------- files (read-only) ---------- */

const PREVIEW_BYTES = 262144;   /* what the device sends for a preview */
let fbPath = '/';

function joinPath(dir, name) { return (dir === '/' ? '' : dir) + '/' + name; }
const fileUrl = path => '/api/preview?path=' + encodeURIComponent(path);

function renderCrumbs(path) {
  const crumb = (label, to) => {
    const b = el('button', 'ghost', label);
    b.addEventListener('click', () => listDir(to));
    return b;
  };
  const nodes = [crumb('/', '/')];
  let at = '';
  for (const part of path.split('/').filter(Boolean)) {
    at += '/' + part;
    if (nodes.length > 1) nodes.push(el('span', '', '/'));
    nodes.push(crumb(part, at));
  }
  $('fb-crumbs').replaceChildren(...nodes);
}

function fbRow(dir, e) {
  const li = el('li');
  const path = joinPath(dir, e.name);
  const name = el('button', 'link', e.name + (e.type === 'dir' ? '/' : ''));
  if (e.type === 'dir') name.addEventListener('click', () => listDir(path));
  else if (e.type === 'file') name.addEventListener('click', () => viewFile(path));
  else name.disabled = true;
  const when = fmtStamp(new Date(e.mtime * 1000).toISOString().slice(0, 16).replace('T', ' '));
  const label = el('span', 'stack');
  label.append(name);
  li.append(icon(e.type === 'dir' ? 'folder' : 'file'), label,
    el('span', 'num', e.type === 'file' ? fmtBytes(e.size) : ''), el('span', 'num when', when));
  if (e.type === 'file') {
    const dl = el('a', 'btn ib ghost');
    dl.href = fileUrl(path);
    dl.download = e.name;
    dl.title = t('com.download');
    dl.setAttribute('aria-label', t('fb.downloadName', [e.name]));
    dl.append(icon('down'));
    li.append(dl);
  } else {
    li.append(el('span', 'ib'));                  /* keeps the columns aligned */
  }
  return li;
}

async function listDir(path) {
  try {
    const d = await api('ls=' + encodeURIComponent(path), null, 10000);
    fbPath = d.path;
    renderCrumbs(d.path);
    const dirFirst = (a, b) => (a.type === 'dir') === (b.type === 'dir') ? a.name.localeCompare(b.name) : a.type === 'dir' ? -1 : 1;
    const entries = d.entries.sort(dirFirst);
    $('fb-list').replaceChildren(...(entries.length ? entries.map((e) => fbRow(d.path, e)) : [el('li', 'empty', t('fb.empty'))]));
  } catch (err) {
    toast(describe(err));
  }
}

/* The preview comes as text/plain; an error comes as JSON. */
async function viewFile(path) {
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), 10000);
  try {
    const res = await fetch(fileUrl(path, true), { signal: ctl.signal, cache: 'no-store' });
    if (!res.ok) throw new Error('HTTP ' + res.status);
    if ((res.headers.get('Content-Type') || '').startsWith('application/json')) throw new ApiError((await res.json()).error);
    const buf = await res.arrayBuffer();
    const text = new TextDecoder().decode(buf);
    $('fb-name').textContent = buf.byteLength >= PREVIEW_BYTES ? t('fb.first', [path]) : path;
    $('fb-text').textContent = new Uint8Array(buf).includes(0) ? t('fb.binary') : text || t('fb.emptyFile');
    $('fb-view').hidden = false;
    $('fb-view').scrollIntoView({ behavior: 'smooth' });
  } catch (err) {
    toast(describe(err));
  } finally {
    clearTimeout(timer);
  }
}

function initFiles() {
  $('fb-close').addEventListener('click', () => { $('fb-view').hidden = true; });
}

/* ---------- start ---------- */

const STATS_MS = 2000;
const PLAYER_MS = 1000;

function refreshStats() { return poll('stats', renderStats); }

let started = false;            /* start() has set up every view */

function initLang() {
  for (const b of document.querySelectorAll('.langsw button')) b.addEventListener('click', () => setLang(b.dataset.lang));
}

/* The visitor's choice, kept for the next visit; without one the browser's languages decide. */
function setLang(l) {
  if (l === lang) return;
  lang = l;
  try { localStorage.setItem('lang', l); } catch (e) { /* private mode */ }
  relang();
}

/* A change of language: the markup at once, then all the page wrote itself, drawn or asked for again. */
function relang() {
  translatePage();
  applyTheme();
  if (loginShown) return setLoginLabel();
  if (!started) return;
  wzAuth.render();
  sysAuth.render();

  refreshStats();
  refreshSongs();
  refreshNetwork();
  applyAdmin();

  if (view === 'setup') {
    showSetupStep(setupStep);

    renderSetupWifi();

  } else {
    const y = scrollY;
    showView(view);
    scrollTo(0, y);
  }
  if (view === 'files' && isAdmin()) listDir(fbPath);
}

/* The login comes first: a browser that has to log in gets the form and nothing else. */
async function start() {
  translatePage();                                /* before the login's form is copied from its template */
  initLang();
  initTheme();
  initLogin();
  await loadAuth();
  if (auth && auth.need_login && !auth.logged_in) return showLogin();
  $('logout').hidden = !auth || !auth.logged_in;
  initRing();
  initVolume();
  initPlayer();
  initUpload();
  initNetwork();
  initServices();
  initVoice();
  initDebug();
  initFiles();
  initSetup();
  initViews();
  checkFirstRun();
  if (view !== 'music') refreshSongs();           /* the overview's play button starts the first song */
  every(STATS_MS, () => !document.hidden, refreshStats);
  every(PLAYER_MS, () => !document.hidden && view === 'music', refreshPlayer);
  every(VOICE_MS, () => !document.hidden && view === 'voice' && isAdmin(), refreshVoice);
  every(NETWORK_MS, () => !document.hidden && (NET_VIEWS.includes(view) || (view === 'setup' && SETUP_STEPS[setupStep] === 'wifi')),
    refreshNetwork);

  every(OVERVIEW_MS, () => !document.hidden && view === 'overview', refreshOverview);
  every(LOG_MS, () => !document.hidden && view === 'debug' && debugTab === 'log' && $('log-follow').checked &&
    $('log-src').value === 'current', refreshLog);
  started = true;
}

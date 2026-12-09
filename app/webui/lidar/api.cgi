#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-only
# Web UI backend (BusyBox httpd CGI): device statistics, volume, the song
# library and the player, network and radio status and control, logs, files
# and the services. One query per request, JSON out; see docs/webui.md.
#
# Reads are GET. Commands must be POST with Content-Type application/json,
# and those that carry data (uploads, Wi-Fi credentials, setting values) POST
# with application/octet-stream: a web page elsewhere in the host's browser
# cannot send either without a CORS preflight, which this server never
# answers. The Host header must be an IP address, which keeps DNS rebinding
# out.
#
# Everything that changes the device or reads more than its status (radios,
# services, settings, logs, files, the Fire OS image, updates, the data
# partition and its backup, the speech models, reboot) is "admin" and only
# answered for clients on the USB network, even with "webui listen any".
# Secrets (Wi-Fi passphrase, API key) go in only: no request returns them,
# but for the owner's backup of settings and data (data_export).
#
# The owner may set a login (see "login" below): one PIN or password, asked
# of the clients that are not on the USB network ("webui auth wifi") or of
# all ("all"). Without a session nothing but "setup" and "login" is answered
# then. A login does not make a client admin.
LIB=/run/lidar-player
FIFO=/run/lidar-player.fifo

HDR=
COOKIE=	# a Set-Cookie value for this answer
hdr() {
	[ -n "$HDR" ] || {
		printf 'Content-Type: application/json\r\nCache-Control: no-store\r\nCross-Origin-Resource-Policy: same-origin\r\n'
		[ -z "$COOKIE" ] || printf 'Set-Cookie: %s\r\n' "$COOKIE"
		printf '\r\n'
	}
	HDR=1
}

fail() { hdr; printf '{"error": "%s"}\n' "$1"; exit 0; }
ok() { hdr; printf '{"ok": true}\n'; exit 0; }

# The answer to a changed service or setting: what lidar-feature said about
# it ($1), whether the change waits for the next boot (it says so), and how
# many changes wait in all
changed() {
	r=false; case $1 in *'next boot'*) r=true ;; esac
	n=0
	for l in $(lidar-feature pending 2>/dev/null); do n=$((n + 1)); done
	hdr
	printf '{"ok": true, "reboot": %s, "pending": %s, "message": "%s"}\n' $r $n "$(esc "$1")"
	exit 0
}

# Changes that are not in effect before the next boot, one name each:
# feature.<service> or <feature>.<key>
pending() {
	lidar-feature pending 2>/dev/null | jesc | awk 'BEGIN { printf "{\"pending\": [" }
		NF { printf "%s\"%s\"", n++ ? ", " : "", $1 }
		END { print "]}" }'
}

# Clients on the USB network: a 169.254.0.0/16 address (httpd writes IPv6
# peers as [addr], IPv4 ones on its dual-stack socket as ::ffff:addr) whose
# route is usb0. Replies to it then only ever leave through usb0, so a Wi-Fi
# host that fakes such a source cannot complete a connection; without usb0
# ("webui listen any") they would follow the default route, hence the check.
USB=	# usb_client's answer, asked once
usb_client() {
	if [ -z "$USB" ]; then
		USB=no
		a=${REMOTE_ADDR#[}; a=${a%]}; a=${a#::ffff:}
		case $a in 169.254.*) ip route get "$a" 2>/dev/null | grep -q ' dev usb0 ' && USB=yes ;; esac
	fi
	[ $USB = yes ]
}

admin() { usb_client || fail "only over the USB network"; }

# JSON string body: backslash and quote escaped, control characters dropped
esc() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr -d '\000-\037'; }

# Tab-separated lines -> the same with backslashes and quotes escaped and
# control characters (tabs and newlines kept) dropped, ready for "%s" in JSON
jesc() { tr -d '\000-\010\013-\037\177' | sed 's/\\/\\\\/g; s/"/\\"/g'; }

# Text -> one JSON string, lines joined with \n
jtext() {
	tr '\t' ' ' | jesc | awk 'BEGIN { printf "\"" } { printf "%s\\n", $0 } END { printf "\"" }'
}

# file -> $v (first line); $2 (default null) if unreadable or empty; no fork
rdv() {
	v=
	[ -r "$1" ] && read -r v < "$1"
	[ -n "$v" ] || v=${2-null}
}

player() { # the player's own state file, or stopped
	if [ -r /run/lidar-player.json ]; then
		cat /run/lidar-player.json
	else
		echo '{"state": "stopped", "id": null, "title": null, "elapsed": 0, "duration": 0}'
	fi
}

send() { # command -> player
	[ -p $FIFO ] || fail "player not running"
	echo "$*" > $FIFO
	ok
}

limit_bytes() {
	mb=$(lidar-feature get webui storage_mb 2>/dev/null)
	echo $(( ${mb:-256} * 1024 * 1024 ))
}

used_bytes() {
	u=$(du -sb $LIB 2>/dev/null | cut -f1)
	echo "${u:-0}"
}

valid_id() { case $1 in '' | *[!0-9-]*) return 1 ;; esac; }

stats() {
	read -r up _ < /proc/uptime
	read -r l1 l5 l15 _ < /proc/loadavg
	read -r _ u n s i w q sq _ < /proc/stat
	model=$(tr -d '\000' < /proc/device-tree/model)
	printf '{"time": %s, "uptime": %s, "model": "%s", "kernel": "%s", "release": "%s",\n' \
		"$(date +%s)" "$up" "$(esc "$model")" "$(uname -r)" "$(esc "$(cat /etc/lidar-release 2>/dev/null)")"
	printf ' "load": [%s, %s, %s],\n' "$l1" "$l5" "$l15"
	f=
	for c in /sys/devices/system/cpu/cpu[0-9]*; do
		rdv $c/cpufreq/scaling_cur_freq
		f="$f${f:+, }$v"
	done
	rdv /sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq; mx=$v
	rdv /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor ''; gov=$v
	printf ' "cpu": {"jiffies": [%s, %s, %s, %s, %s, %s, %s], "freq_khz": [%s], "max_khz": %s, "governor": "%s"},\n' \
		"$u" "$n" "$s" "$i" "$w" "$q" "$sq" "$f" "$mx" "$(esc "$gov")"
	awk '/^MemTotal:/ { t = $2 } /^MemAvailable:/ { a = $2 }
		END { printf " \"mem\": {\"total_kb\": %d, \"available_kb\": %d},\n", t, a }' /proc/meminfo
	# the voice of the assistant: busy preparing its phrases after an install
	jfile /run/lidar-tts.json; printf ' "tts": %s,\n' "$j"
	# a speech model being installed (lidar-models): its state and percentage
	# while it runs, for the page's banner; no fork
	mdl=null
	if [ -r $MODELS_PROGRESS ] && IFS='	' read -r ms mp _ < $MODELS_PROGRESS; then
		case $mp in '' | *[!0-9]*) mp=0 ;; esac
		case $ms in download | unpack | verify) mdl="{\"state\": \"$ms\", \"percent\": $mp}" ;; esac
	fi
	printf ' "models": %s,\n' "$mdl"
	# board temperature sensors: "<chip> <bus-addr> <millidegrees>" per line
	t=
	for h in /sys/class/hwmon/hwmon*; do
		[ -r $h/temp1_input ] || continue
		rdv $h/name '?'; chip=$v
		rdv $h/temp1_input; mc=$v
		dev=$(readlink -f $h/device)
		t="$t$chip ${dev##*/} $mc
"
	done
	printf '%s' "$t" | awk 'BEGIN { printf " \"temps\": [" }
		NF == 3 { printf "%s{\"name\": \"%s (i2c%s 0x%s)\", \"c\": %s}", n++ ? ", " : "",
			toupper($1), substr($2, 1, index($2, "-") - 1), substr($2, index($2, "-") + 3),
			$3 == "null" ? "null" : sprintf("%.2f", $3 / 1000) }
		END { print "]," }'
	light=null
	for d in /sys/bus/iio/devices/iio:device*; do
		rdv $d/name ''
		[ "$v" = tsl2540 ] || continue
		rdv $d/in_illuminance_raw; vis=$v
		rdv $d/in_intensity_ir_raw; ir=$v
		light="{\"visible\": $vis, \"ir\": $ir}"
	done
	printf ' "light": %s,\n' "$light"
	r=
	for g in /sys/class/regulator/regulator.*; do
		rdv $g/microvolts 0
		[ "$v" != 0 ] || continue	# unreadable, or the dummy regulator
		uv=$v
		rdv $g/name ''
		r="$r${r:+, }{\"name\": \"$(esc "$v")\", \"mv\": $((uv / 1000))}"
	done
	printf ' "rails": [%s],\n' "$r"
	vol=null
	if [ -r /run/lidar-volume.state ]; then
		read -r level mute vmax < /run/lidar-volume.state
		m=false; [ "$mute" = 1 ] && m=true
		[ "${vmax:-0}" -gt 0 ] && vol=$(awk -v l="$level" -v v="$vmax" -v m=$m 'BEGIN {
			printf "{\"percent\": %d, \"muted\": %s, \"db\": %.1f}", (l * 100 + v / 2) / v, m, (l - 127) / 2 }')
	fi
	printf ' "volume": %s,\n' "$vol"
	mic=false
	ev=$(awk '/^N: Name="gpio-keys"/ { k = 1 } k && /^H: / {
		for (i = 1; i <= NF; i++) if ($i ~ /^event/) print $i; exit }' /proc/bus/input/devices)
	if [ -n "$ev" ]; then
		evtest --query /dev/input/$ev EV_SW SW_MUTE_DEVICE >/dev/null 2>&1
		[ $? = 10 ] && mic=true
	fi
	dsp=false; [ -e /run/lidar-dsp/ready ] && dsp=true
	printf ' "mic_muted": %s, "dsp": %s,\n' "$mic" "$dsp"
	# LED ring: 12 x red, green, blue, scaled to 0..255, one awk for all
	files=
	for k in 1 2 3 4 5 6 7 8 9 10 11 12; do
		for c in red green blue; do
			files="$files /sys/class/leds/ring$k:$c/brightness"
		done
	done
	rdv /sys/class/leds/ring1:red/max_brightness 255; mb=$v
	# shellcheck disable=SC2086 # the list is meant to split
	awk -v mb="$mb" 'BEGIN { if (mb <= 0) mb = 255 } FNR == 1 { b[n++] = int($1 * 255 / mb) }
		END { printf " \"ring\": ["
		      for (i = 0; i < 36; i += 3) printf "%s[%d, %d, %d]", i ? ", " : "", b[i], b[i + 1], b[i + 2]
		      print "]," }' $files 2>/dev/null
	rdv /sys/class/net/usb0/statistics/rx_bytes; rx=$v
	rdv /sys/class/net/usb0/statistics/tx_bytes; tx=$v
	printf ' "net": {"rx_bytes": %s, "tx_bytes": %s},\n' "$rx" "$tx"
	printf ' "player": %s}\n' "$(player)"
}

services() {
	sv=
	while read -r name group on _ _ desc; do
		[ -n "$name" ] || continue
		e=false; [ "$on" = on ] && e=true
		sv="$sv${sv:+, }{\"name\": \"$(esc "$name")\", \"group\": \"$(esc "$group")\", \"enabled\": $e, \"description\": \"$(esc "$desc")\"}"
	done <<-EOF
	$(lidar-feature list)
	EOF
	printf '{"services": [%s]}\n' "$sv"
}

songs() {
	s=
	for f in $LIB/*.wav; do
		[ -e "$f" ] || continue
		id=${f##*/}; id=${id%.wav}
		rdv $LIB/$id.title ''; title=$v
		rdv $LIB/$id.duration 0; d=$v
		s="$s${s:+,
 }{\"id\": \"$id\", \"title\": \"$(esc "$title")\", \"duration\": $d, \"bytes\": $(stat -c %s "$f" 2>/dev/null || echo 0)}"
	done
	printf '{"songs": [%s],\n "used_bytes": %s, "limit_bytes": %s}\n' "$s" "$(used_bytes)" "$(limit_bytes)"
}

upload() {
	len=${CONTENT_LENGTH:-0}
	case $len in '' | *[!0-9]*) fail "bad length" ;; esac
	[ "$len" -gt 44 ] || fail "empty upload"
	[ -d $LIB ] || fail "player not running"
	# leftovers of uploads whose CGI died
	for f in $LIB/.upload.*; do
		[ -e "$f" ] && ! kill -0 "${f##*-}" 2>/dev/null && rm -f "$f"
	done
	limit=$(limit_bytes)
	# 64 KB stay free for the small title and duration files
	[ $(( $(used_bytes) + len + 65536 )) -le "$limit" ] ||
		fail "library full (limit $((limit / 1024 / 1024)) MB)"
	id=$(printf '%012d-%05d' "$(date +%s)" $$)
	tmp=$LIB/.upload.$id
	trap 'rm -f "$tmp"' EXIT
	head -c "$len" > "$tmp"
	# short: the client went away, or the library's tmpfs is full
	[ "$(stat -c %s "$tmp")" = "$len" ] || fail "incomplete upload (library full?)"
	d=$(lidar-player info "$tmp" 2>/dev/null) || fail "not a 48 kHz 16-bit stereo PCM WAV"
	t=$(busybox-extras httpd -d "$title" | tr -d '\000-\037' | cut -c1-200)
	printf '%s\n' "${t:-Untitled}" > $LIB/$id.title
	echo "$d" > $LIB/$id.duration
	mv "$tmp" $LIB/$id.wav
	trap - EXIT
	printf '{"ok": true, "id": "%s"}\n' "$id"
}

# ---------- network and radios ----------

wifi_json() {
	lidar-wifi status 2>/dev/null | jesc | awk -F= '
		function s(k) { return (k in v && v[k] != "") ? "\"" v[k] "\"" : "null" }
		function n(k) { return (k in v && v[k] != "") ? v[k] + 0 : "null" }
		{ k = $1; x = substr($0, length(k) + 2) }
		k == "ipv4" || k == "ipv6" { a[k] = a[k] (a[k] == "" ? "" : ", ") "\"" x "\""; next }
		{ v[k] = x }
		END {
			printf "{\"state\": %s, \"ssid\": %s, \"configured\": %s, \"freq\": %s, \"signal\": %s, \"bitrate\": %s, \"ipv4\": [%s], \"ipv6\": [%s]}",
				s("state"), s("ssid"), s("configured"), n("freq"), n("signal"), n("bitrate"), a["ipv4"], a["ipv6"]
		}'
}

bt_json() {
	if [ ! -d /sys/class/bluetooth/hci0 ]; then
		printf '{"present": false}'
		return
	fi
	# speaker: lidar-bluetooth's daemon runs; pairing: its pairing mode is on
	sp=false; [ -p /run/lidar-bluetooth.fifo ] && pgrep -f 'lidar-bluetooth daemon' >/dev/null && sp=true
	pm=false; [ -e /run/lidar-bluetooth.pairing ] && pm=true
	timeout 2 btmgmt info 2>/dev/null | tr '\t' ' ' | jesc | awk -v sp=$sp -v pm=$pm '
		/^[[:space:]]+addr / { addr = $2 }
		/current settings:/ { pw = / powered( |$)/ }
		/^[[:space:]]+name / { sub(/^[[:space:]]+name /, ""); name = $0 }
		END { printf "{\"present\": true, \"powered\": %s, \"address\": \"%s\", \"name\": \"%s\", \"speaker\": %s, \"pairing\": %s}",
			pw ? "true" : "false", addr, name, sp, pm }'
}

# Phones paired with the speaker (lidar-bluetooth devices: address,
# connected, name; tab-separated, the name last)
bt_devices() {
	lidar-bluetooth devices 2>/dev/null | jesc | awk -F '\t' 'BEGIN { printf "{\"devices\": [" }
		NF >= 3 { n = $0; sub(/^[^\t]*\t[^\t]*\t/, "", n); gsub(/\t/, " ", n)
			printf "%s{\"address\": \"%s\", \"connected\": %s, \"name\": \"%s\"}",
				c++ ? ", " : "", $1, $2 == "yes" ? "true" : "false", n }
		END { print "]}" }'
}

# The first line of the agent's answer to a CLI command. Not ot-ctl: it exits
# after "Done" with the prompt unread, and the agent logs every such call as
# a reset connection. socat closes its side first and reads to the end.
otc() {
	o=$(printf '%s\n' "$*" | timeout 3 socat -t 1 - UNIX-CONNECT:/run/openthread-wpan0.sock 2>/dev/null) || return
	printf '%s\n' "${o%%
*}" | jesc
}

radio_json() {
	t=null
	# a stalled agent costs one timeout, not five
	if pgrep -x otbr-agent >/dev/null && st=$(otc state) && [ -n "$st" ]; then
		t="{\"state\": \"$st\", \"channel\": \"$(otc channel)\", \"network\": \"$(otc networkname)\", \"panid\": \"$(otc panid)\", \"border_routing\": \"$(otc br state)\"}"
	fi
	te=false; lidar-feature enabled thread && te=true
	ze=false; lidar-feature enabled zigbee && ze=true
	zb=false; pgrep -x zigbeed >/dev/null && zb=true
	printf '"thread": {"enabled": %s, "agent": %s}, "zigbee": {"enabled": %s, "bridge": %s}' "$te" "$t" "$ze" "$zb"
}

network() {
	printf '{"wifi": %s, "bluetooth": %s, %s}\n' "$(wifi_json)" "$(bt_json)" "$(radio_json)"
}

wifi_scan() {
	lidar-wifi scan 2>/dev/null | jesc | awk -F '\t' 'BEGIN { printf "{\"networks\": [" }
		NF >= 4 { printf "%s{\"signal\": %s, \"bands\": \"%s\", \"security\": \"%s\", \"ssid\": \"%s\"}",
			n++ ? ", " : "", $1 + 0, $2, $3, $4 }
		END { print "]}" }'
}

body_len() { # at most $1 bytes of request body -> $len; in this shell, so fail ends the request
	len=${CONTENT_LENGTH:-0}
	case $len in '' | *[!0-9]*) fail "bad length" ;; esac
	[ "$len" -le "$1" ] || fail "request too long"
}

# body: SSID, newline, passphrase
wifi_connect() {
	body_len 200
	b=$(head -c "$len")
	ssid=${b%%
*}
	pass=${b#*
}
	[ "$ssid" != "$b" ] || fail "expected the SSID and the passphrase on two lines"
	# checked before anything is saved: a new SSID with the old passphrase
	# would join nothing at the next boot
	case $pass in *[![:print:]]*) pass= ;; esac
	[ ${#pass} -ge 8 ] && [ ${#pass} -le 63 ] ||
		fail "invalid passphrase (8-63 printable ASCII characters)"
	lidar-feature enabled wifi || fail "the wifi service is off (enable it, then reboot)"
	lidar-feature set wifi ssid "$ssid" >/dev/null 2>&1 || fail "invalid SSID (1-32 bytes)"
	# on standard input, as in set_setting: not in the process list
	printf '%s\n' "$pass" | lidar-feature set wifi passphrase >/dev/null 2>&1 ||
		fail "invalid passphrase (8-63 printable ASCII characters)"
	lidar-wifi restart >/dev/null 2>&1 || fail "Wi-Fi did not start (see the kernel log)"
	ok
}

bt_scan() {
	[ -d /sys/class/bluetooth/hci0 ] || fail "no Bluetooth controller"
	# "hci0 dev_found: <addr> type <LE Public|LE Random|BR/EDR> rssi <n> flags ...",
	# then the advertised "name <name>"; discovery ends by itself
	timeout 15 btmgmt find 2>/dev/null | tr '\t' ' ' | jesc | awk '
		/dev_found: / {
			a = $0; sub(/.*dev_found: /, "", a); cur = a; sub(/ .*/, "", cur)
			t = a; sub(/^[^ ]+ type /, "", t); sub(/ rssi .*/, "", t)
			r = a; sub(/.* rssi /, "", r); r = r + 0
			if (!(cur in rssi) || r > rssi[cur]) rssi[cur] = r
			type[cur] = t
			next
		}
		/^[[:space:]]*name / && cur != "" { nm = $0; sub(/^[[:space:]]*name /, "", nm); name[cur] = nm }
		END {
			printf "{\"devices\": ["
			for (d in rssi) printf "%s{\"address\": \"%s\", \"type\": \"%s\", \"rssi\": %d, \"name\": \"%s\"}",
				n++ ? ", " : "", d, type[d], rssi[d], name[d]
			print "]}"
		}'
}

# ---------- debug ----------

klog() { # this boot's kernel log, or the previous boot's from pstore
	if [ "$val" = previous ]; then
		f=$(ls /sys/fs/pstore/console-ramoops* /sys/fs/pstore/dmesg-ramoops* 2>/dev/null | head -n 1)
		[ -n "$f" ] || { printf '{"text": null}\n'; return; }
		printf '{"text": %s}\n' "$(tail -n 3000 "$f" | jtext)"
	else
		printf '{"text": %s}\n' "$(dmesg | tail -n 3000 | jtext)"
	fi
}

system_info() {
	printf '{"text": %s}\n' "$({
		echo '# df -h'; df -h
		echo; echo '# mounts'; cat /proc/mounts
		echo; echo '# lsmod'; lsmod
	} 2>&1 | jtext)"
}

# ---------- services and settings ----------

settings() {
	lidar-feature settings --raw | jesc | awk -F '\t' 'BEGIN { printf "{\"settings\": [" }
		NF >= 6 { printf "%s{\"feature\": \"%s\", \"key\": \"%s\", \"value\": \"%s\", \"default\": \"%s\", \"allowed\": \"%s\", \"description\": \"%s\"}",
			n++ ? ",\n " : "", $1, $2, $3, $4, $5, $6 }
		END { print "]}" }'
}

setting_name() { # $val = <feature>.<key> -> $sf, $sk
	case $val in *.* ) ;; *) fail "bad setting" ;; esac
	sf=${val%%.*}; sk=${val#*.}
	case $sf$sk in '' | *[!a-z0-9_]*) fail "bad setting" ;; esac
	# the login has its own request, which asks for the current one
	case $sf.$sk in webui.auth | webui.auth_*) fail "the login is changed with auth_set (Security, Login)" ;; esac
}

# body: the new value, handed on as standard input: a secret must not show
# in the process list
set_setting() {
	setting_name
	body_len 256
	msg=$(head -c "$len" | lidar-feature set "$sf" "$sk" 2>&1) || fail "$(esc "$msg")"
	changed "$msg"
}

# First-run setup: whether it was finished and whether this client may run
# it (the page opens it by itself for those who can); and the login: its
# scope, PIN or password, whether this client has to log in and whether it
# has. "listen" is for the page's warning about a PIN on Wi-Fi.
setup_state() {
	d=false; [ "$(lidar-feature get webui setup_done 2>/dev/null)" = yes ] && d=true
	u=false; usb_client && u=true
	k=null; [ $scope = off ] || k="\"$(lidar-feature get webui auth_kind 2>/dev/null)\""
	n=false; need_login && n=true
	l=false; session_ok && l=true
	printf '{"done": %s, "admin": %s, "auth": "%s", "auth_kind": %s, "need_login": %s, "logged_in": %s, "listen": "%s"}\n' \
		$d $u $scope "$k" $n $l "$(lidar-feature get webui listen 2>/dev/null)"
}

# The API key of the voice assistant: whether one is set and its last four
# characters, never more
voice_key() {
	k=$(lidar-feature get voice api_key 2>/dev/null)
	if [ -n "$k" ]; then
		rest=${k%????}
		printf '{"set": true, "last4": "%s"}\n' "$(esc "${k#"$rest"}")"
	else
		printf '{"set": false, "last4": null}\n'
	fi
}

# Tries the stored key: the model list of the Anthropic API, over TLS with
# the image's CA bundle. The request, key included, reaches socat on its
# standard input (printf is the shell's own): never an argument, a URL or a
# log line. Only the status line of the answer is read.
voice_key_test() {
	k=$(lidar-feature get voice api_key 2>/dev/null)
	[ -n "$k" ] || fail "no API key set"
	h=api.anthropic.com
	r=$(printf 'GET /v1/models?limit=1 HTTP/1.1\r\nHost: %s\r\nx-api-key: %s\r\nanthropic-version: 2023-06-01\r\nConnection: close\r\n\r\n' "$h" "$k" |
		timeout 20 socat -t 10 - "OPENSSL:$h:443,verify=1,cafile=/etc/ssl/certs/ca-certificates.crt" 2>/dev/null |
		head -n 1 | tr -d '\r')
	case $r in
	'HTTP/1.1 200'*) printf '{"result": "ok"}\n' ;;
	'HTTP/1.1 401'* | 'HTTP/1.1 403'*) printf '{"result": "invalid"}\n' ;;
	'HTTP/1.1 '[0-9]*) printf '{"result": "error", "status": "%s"}\n' "$(esc "${r#HTTP/1.1 }")" ;;
	*) printf '{"result": "offline"}\n' ;;
	esac
}

# ---------- voice ----------

# A state file under /run that holds one JSON object on one line -> $j, or
# null; reads without a fork (the Voice page asks a few times a second)
jfile() {
	j=
	[ -r "$1" ] && IFS= read -r j < "$1"
	case $j in '{'*'}') ;; *) j=null ;; esac
}

# What the microphones hear (lidar-voice: the beams and the one chosen), the
# last wake word, speech recognition and output, and the assistant's state
# (timers, alarms, last utterance)
voice_state() {
	jfile /run/lidar-voice.json; printf '{"voice": %s, ' "$j"
	jfile /run/lidar-wake.json; printf '"wake": %s, ' "$j"
	jfile /run/lidar-stt.json; printf '"stt": %s, ' "$j"
	jfile /run/lidar-tts.json; printf '"tts": %s, ' "$j"
	jfile /run/lidar-assistant.json; printf '"assistant": %s}\n' "$j"
}

# "seq" of the assistant's last utterance -> $seq, empty before the first
last_seq() {
	jfile /run/lidar-assistant.json
	seq=
	case $j in *'"last":{"seq":'*) seq=${j##*\"last\":\{\"seq\":}; seq=${seq%%[!0-9]*} ;; esac
}

# body: one line for the assistant, as if it had been spoken. Written to its
# FIFO (opened read-write: never blocks, even if nobody reads), then its
# state is awaited for up to 6 s (the weather can take a few): "answered"
# says whether "last" there is the answer to this line.
assistant_say() {
	body_len 1200	# 300 characters, each up to 4 bytes of UTF-8
	t=$(head -c "$len" | tr -d '\000-\037\177')
	[ -n "$t" ] || fail "nothing to say"
	# "!..." lines are the daemon's own commands, not utterances
	case $t in '!'*) fail "not an utterance" ;; esac
	[ -p /run/lidar-assistant.fifo ] || fail "assistant service off"
	last_seq; was=$seq
	printf '%s\n' "$t" 1<> /run/lidar-assistant.fifo
	a=false; n=0
	while [ $n -lt 60 ]; do
		sleep 0.1
		last_seq
		[ "$seq" = "$was" ] || { a=true; break; }
		n=$((n + 1))
	done
	printf '{"answered": %s, "assistant": %s}\n' $a "$j"
}

# ---------- speech models ----------

# lidar-models install writes its progress here, one line, tab-separated:
# <state> <percent> <language> <voice> <message>
MODELS_PROGRESS=/run/lidar-models.progress

# The progress line -> $j (JSON, or null without one) and $ms, its state
models_progress() {
	j=null ms=
	[ -r $MODELS_PROGRESS ] && IFS='	' read -r ms mp ml mv mm < $MODELS_PROGRESS || return 0
	case $ms in download | unpack | verify | done | error) ;; *) ms=; return 0 ;; esac
	case $mp in '' | *[!0-9]*) mp=0 ;; esac
	j="{\"state\": \"$ms\", \"percent\": $mp, \"lang\": \"$(esc "$ml")\", \"voice\": \"$(esc "$mv")\", \"message\": \"$(esc "$mm")\"}"
}

# What lidar-models status says (the language installed, its size, free
# space, whether an install runs, what can be installed with the MB to
# download and installed) and the progress of the last install
models_status() {
	models_progress
	lidar-models status 2>/dev/null | jesc | awk -F= '
		function n(k) { return (k in v && v[k] ~ /^[0-9]+$/) ? v[k] : "null" }
		{ k = $1; x = substr($0, length(k) + 2) }
		k == "available" {
			if (split(x, a, " ") == 4)
				av = av (av == "" ? "" : ", ") sprintf("{\"lang\": \"%s\", \"voice\": \"%s\", \"download_mb\": %d, \"size_mb\": %d}", a[1], a[2], a[3], a[4])
			next
		}
		{ v[k] = x }
		END {
			i = "null"
			if (split(v["installed"], a, " ") == 2)
				i = sprintf("{\"lang\": \"%s\", \"voice\": \"%s\"}", a[1], a[2])
			printf "{\"installed\": %s, \"size_mb\": %s, \"free_mb\": %s, \"busy\": %s, \"available\": [%s],", \
				i, n("size_mb"), n("free_mb"), v["busy"] == "1" ? "true" : "false", av
		}'
	printf ' "progress": %s}\n' "$j"
}

# Starts lidar-models install <language> ($val: en or de; German with the
# voice set under Voice, "voice voice_de"). It downloads about 120 MB and
# takes minutes, so it goes on in a session of its own with nothing open
# towards httpd, and the page follows it with "models". Only its start is
# waited for (the first progress line past its checks, at most 10 s): what
# refuses it (no space, the models' directory in RAM) is the error of this
# request.
models_install() {
	case $val in en | de) ;; *) fail "bad language" ;; esac
	case $(lidar-models status 2>/dev/null) in *busy=1*) fail "a speech model is being installed already" ;; esac
	rm -f $MODELS_PROGRESS
	setsid lidar-models install "$val" < /dev/null > /dev/null 2>&1 &
	n=0
	while [ $n -lt 50 ]; do
		sleep 0.2
		models_progress
		case $ms in
		error) fail "$(esc "${mm:-the install did not start}")" ;;
		download | unpack | done) ok ;;
		esac
		n=$((n + 1))
	done
	# still checking what is installed: it runs
	case $(lidar-models status 2>/dev/null) in *busy=1*) ok ;; esac
	fail "the install did not start"
}

# ---------- files (read-only) ----------

fpath() { # URL-encoded absolute path -> $p, canonical
	p=$(busybox-extras httpd -d "$1")
	case $p in /*) ;; *) fail "bad path" ;; esac
	p=$(realpath "$p" 2>/dev/null) || fail "no such path"
}

ls_dir() {
	fpath "$val"
	[ -d "$p" ] || fail "not a directory"
	printf '{"path": "%s", "entries": [' "$(esc "$p")"
	# type|size|mtime|path; the path may hold "|", so it is what follows the third
	find "$p" -mindepth 1 -maxdepth 1 -exec stat -L -c '%F|%s|%Y|%n' {} + 2>/dev/null | tr '\t' ' ' | jesc | awk -F '|' '{
		n = $0; sub(/^[^|]*\|[^|]*\|[^|]*\|/, "", n); sub(/.*\//, "", n)
		t = $1 == "directory" ? "dir" : ($1 ~ /regular/ ? "file" : "other")
		printf "%s{\"name\": \"%s\", \"type\": \"%s\", \"size\": %d, \"mtime\": %d}", c++ ? ",\n " : "", n, t, $2, $3 }'
	printf ']}\n'
}

# Download, or with "&view" the first 256 KB as plain text. Device nodes,
# the kernel message stream, process memory and debugfs (whose register
# dumps can stall the bus on clock-gated blocks) are refused.
get_file() {
	fpath "$val"
	case $p in
	/dev/* | /proc/kmsg | /proc/kcore | /proc/*/mem | /proc/*/pagemap | /sys/kernel/debug/*)
		fail "not readable from here" ;;
	# the settings wherever they live (fpath resolved the link /etc/lidar.conf),
	# their copy from boot and a restored backup waiting for the next boot:
	# they hold the secrets
	/etc/lidar.conf* | /media/system/etc/lidar.conf* | /media/data/etc/lidar.conf* | /media/data/.restore* | /run/lidar.conf.boot*)
		fail "not readable from here" ;;
	esac
	[ -f "$p" ] || fail "not a regular file"
	[ -r "$p" ] || fail "not readable"
	n=$(printf '%s' "${p##*/}" | tr -c 'A-Za-z0-9._-' '_')
	case $QUERY_STRING in
	*'&view'*)
		printf 'Content-Type: text/plain; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\nCross-Origin-Resource-Policy: same-origin\r\nCache-Control: no-store\r\n\r\n'
		timeout 5 head -c 262144 "$p"
		;;
	*)
		printf 'Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename="%s"\r\nX-Content-Type-Options: nosniff\r\nCross-Origin-Resource-Policy: same-origin\r\nCache-Control: no-store\r\n\r\n' "$n"
		timeout 60 cat "$p"
		;;
	esac
}

# Fire OS as a whole, for the owner to keep: system_a, where lidar-fireos
# looks for it, while lidar runs from system_b. Sets $dev, empty otherwise.
fireos_image_dev() {
	dev=/dev/disk/by-partlabel/system_a
	case " $(cat /proc/cmdline) " in *' lidar.slot=b '*) ;; *) dev= ;; esac
	[ -z "$dev" ] || [ -b $dev ] || dev=
}

# The files lidar takes from Fire OS (lidar-fireos): what the copy on the
# slot holds, the copy as a backup to download, a backup to upload; and the
# size of the Fire OS partition if its image can be downloaded
fireos_status() {
	out=$(lidar-fireos status 2>/dev/null) || fail "booted slot not mounted"
	f=false; case $out in *fireos=yes*) f=true ;; esac
	ib=null
	fireos_image_dev
	if [ $f = true ] && [ -n "$dev" ]; then
		d=$(readlink -f $dev)
		rdv "/sys/class/block/${d##*/}/size" 0
		ib=$((v * 512))
	fi
	printf '{"fireos": %s, "image_bytes": %s, "files": [' $f $ib
	printf '%s\n' "$out" | grep -v '^fireos=' | jesc | awk -F '\t' '{
		printf "%s{\"group\": \"%s\", \"name\": \"%s\", \"required\": %s, \"size\": %s, \"sha256\": \"%s\"}",
			c++ ? ", " : "", $1, $2, $3 == "required" ? "true" : "false", $4 == "" ? "null" : $4, $5 }'
	printf ']}\n'
}

fireos_export() { # writes its own headers
	t=/run/lidar-fireos-export.$$
	trap 'rm -f "$t"' EXIT
	lidar-fireos export "$t" >/dev/null 2>&1 || fail "nothing to export yet"
	printf 'Content-Type: application/x-tar\r\nContent-Disposition: attachment; filename="lidar-fireos-backup.tar"\r\nX-Content-Type-Options: nosniff\r\nCross-Origin-Resource-Policy: same-origin\r\nCache-Control: no-store\r\n\r\n'
	cat "$t"
}

# The Fire OS partition, compressed, straight from the block device: opened
# for reading only, never mounted here, nothing on the device changes. No
# length is known in advance, and it takes minutes: no timeout.
fireos_image() { # writes its own headers
	fireos_image_dev
	[ -n "$dev" ] && lidar-fireos status 2>/dev/null | grep -q '^fireos=yes$' ||
		fail "no Fire OS on system_a"
	printf 'Content-Type: application/gzip\r\nContent-Disposition: attachment; filename="fireos-system_a.img.gz"\r\nX-Content-Type-Options: nosniff\r\nCross-Origin-Resource-Policy: same-origin\r\nCache-Control: no-store\r\n\r\n'
	nice gzip -1 -c < $dev
}

fireos_import() {
	body_len 16777216
	[ "$len" -gt 0 ] || fail "empty upload"
	t=/run/lidar-fireos-import.$$
	trap 'rm -f "$t"' EXIT
	head -c "$len" > "$t"
	[ "$(stat -c %s "$t")" = "$len" ] || fail "incomplete upload"
	out=$(lidar-fireos import "$t" 2>&1) || fail "$(esc "${out#lidar-fireos: }")"
	hdr
	c=false; case $out in *imported*) c=true ;; esac
	printf '{"ok": true, "changed": %s, "message": "%s"}\n' $c "$(esc "${out#lidar-fireos: }")"
}

# ---------- updates and the data partition ----------

# lidar-update status and lidar-data status (its keys as "data.<key>") as
# one object: the release that runs, what keeps an update from starting, an
# update under way, how the last one went, and the data partition. Why an
# update failed is "failure": "error" is what every answer has for a request
# that failed.
update_status() {
	{ lidar-update status; lidar-data status | sed 's/^/data./'; } 2>/dev/null | jesc | awk -F= '
		function s(k) { return (k in v && v[k] != "") ? "\"" v[k] "\"" : "null" }
		function n(k) { return (k in v && v[k] ~ /^[0-9]+$/) ? v[k] : "null" }
		{ k = $1; x = substr($0, length(k) + 2) }
		k == "blocker" { b = b (b == "" ? "" : ", ") "\"" x "\""; next }
		{ v[k] = x }
		END {
			p = "null"
			if ("progress" in v && split(v["progress"], a, " ") == 2)
				p = sprintf("{\"bytes\": %.0f, \"total\": %.0f}", a[1], a[2])
			# "<result> <version> <from> <time>"; <from> is empty without a release file
			l = "null"
			if ("last" in v && (c = split(v["last"], w, " ")) >= 3)
				l = sprintf("{\"result\": \"%s\", \"version\": \"%s\", \"from\": \"%s\", \"time\": %.0f}",
					w[1], w[2], c > 3 ? w[3] : "", w[c])
			r = v["data.restore"] == "pending" ? "true" : "false"
			printf "{\"version\": %s, \"slot\": %s, \"other_holds\": %s, \"latest\": %s, \"blockers\": [%s], \"phase\": %s, \"target\": %s,\n", \
				s("version"), s("slot"), s("other_holds"), s("latest"), b, s("phase"), s("target")
			printf " \"progress\": %s, \"failure\": %s, \"pending\": %s, \"last\": %s,\n", p, s("error"), s("pending"), l
			printf " \"data\": {\"state\": %s, \"size_mb\": %s, \"free_mb\": %s, \"restore\": %s}}\n", \
				s("data.state"), n("data.size_mb"), n("data.free_mb"), r
		}'
}

# The newest release (lidar-update check asks GitHub: a few seconds)
update_check() {
	out=$(timeout 30 lidar-update check 2>&1) || {
		out=${out##*lidar-update: }
		fail "$(esc "${out:-the release server did not answer}")"
	}
	printf '{"latest": "%s"}\n' "$(esc "$out")"
}

# Starts lidar-update install ($val: the version, empty for the newest;
# "&skip_image": --skip-image-backup). It runs for minutes, so only its
# checks are waited for (--detach: it then goes on in a session of its own
# with nothing open towards httpd), and the page follows it with "update".
# What refuses an update (one already running, a blocker, no answer from
# the release server) is the error of this request.
update_install() {
	case $val in '' | v[0-9]*.[0-9]*.[0-9]*) ;; *) fail "bad version" ;; esac
	case $val in *[!A-Za-z0-9.-]*) fail "bad version" ;; esac
	s=; case $QUERY_STRING in *'&skip_image'*) s=--skip-image-backup ;; esac
	# shellcheck disable=SC2086 # $val and $s may be empty
	out=$(timeout 30 lidar-update install --detach $val $s 2>&1 < /dev/null) || {
		out=${out##*lidar-update: }
		fail "$(esc "${out:-the update did not start}")"
	}
	ok
}

# Formats userdata for lidar (lidar-data init --erase), which erases what
# Fire OS kept there: only as data_init=erase, after the page asked
data_init() {
	[ "$val" = erase ] || fail "data_init erases the userdata partition: send data_init=erase"
	out=$(lidar-data init --erase 2>&1) || fail "$(esc "${out##*lidar-data: }")"
	ok
}

# Settings and data as a tar archive (lidar-data export) for the owner to
# keep; it holds the secrets in lidar.conf. Written to a file first, so a
# failure is an answer rather than half a download.
data_export() { # writes its own headers
	t=/run/lidar-data-export.$$
	trap 'rm -f "$t"' EXIT
	out=$(umask 077; lidar-data export "$t" 2>&1) || fail "$(esc "${out##*lidar-data: }")"
	printf 'Content-Type: application/x-tar\r\nContent-Disposition: attachment; filename="lidar-backup.tar"\r\nX-Content-Type-Options: nosniff\r\nCross-Origin-Resource-Policy: same-origin\r\nCache-Control: no-store\r\n\r\n'
	cat "$t"
}

# body: a backup made by data_export, at most 64 MB as lidar-data takes;
# lidar-data import checks it and stages it for the next boot
data_import() {
	body_len 67108864
	[ "$len" -gt 0 ] || fail "empty upload"
	t=/run/lidar-data-import.$$
	trap 'rm -f "$t"' EXIT
	(umask 077; head -c "$len" > "$t")
	[ "$(stat -c %s "$t")" = "$len" ] || fail "incomplete upload"
	out=$(lidar-data import "$t" 2>&1) || fail "$(esc "${out##*lidar-data: }")"
	ok
}

# ---------- login ----------

# One PIN or password for the whole interface, kept as a sha512-crypt hash
# ("webui auth_hash", from cryptpw with a random salt). "webui auth" says of
# whom it is asked: wifi (clients that are not on the USB network) or all;
# without a hash there is no login. The PIN or password only ever travels on
# standard input, never as an argument, and is written nowhere.
#
# A login gives the browser a random token in the cookie lidar_session, good
# for 30 days. Under $AUTH (gone with a reboot):
#   sessions/<sha256 of the token>  when the session ends
#   fail/<client address>, fail/all "<failed attempts in a row> <locked until>"
#   lock                            flock: one check of a PIN at a time
# Times are seconds since boot (/proc/uptime): the wall clock jumps when NTP
# sets it (there is no RTC).
AUTH=/run/lidar-webauth
SESSION_S=2592000

now() { read -r now _ < /proc/uptime; now=${now%.*}; }

auth_load() { # -> $scope (off, wifi, all) and $ahash
	ahash=
	scope=$(lidar-feature get webui auth 2>/dev/null)
	case $scope in
	wifi | all) ahash=$(lidar-feature get webui auth_hash 2>/dev/null); [ -n "$ahash" ] || scope=off ;;
	*) scope=off ;;
	esac
}

need_login() { # is the login asked of this client?
	case $scope in
	all) return 0 ;;
	wifi) ! usb_client ;;
	*) return 1 ;;
	esac
}

# The token in the cookie -> $sid, the name of its session file
session_id() {
	c="; $HTTP_COOKIE"
	case $c in *'; lidar_session='*) ;; *) return 1 ;; esac
	t=${c##*; lidar_session=}; t=${t%%;*}
	case $t in *[!0-9a-f]*) return 1 ;; esac
	[ ${#t} = 64 ] || return 1
	sid=$(printf %s "$t" | sha256sum); sid=${sid%% *}
}

session_ok() {
	[ $scope != off ] && session_id || return 1
	rdv "$AUTH/sessions/$sid" 0
	now
	[ "$v" -gt "$now" ] 2>/dev/null
}

session_new() { # a new session for this browser, its cookie into the answer
	t=$(head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n')
	[ ${#t} = 64 ] || fail "no random numbers"
	sid=$(printf %s "$t" | sha256sum); sid=${sid%% *}
	auth_dir
	now
	echo $((now + SESSION_S)) > "$AUTH/sessions/$sid"
	COOKIE="lidar_session=$t; Max-Age=$SESSION_S; Path=/; HttpOnly; SameSite=Strict"
}

session_end() { COOKIE='lidar_session=; Max-Age=0; Path=/; HttpOnly; SameSite=Strict'; }

auth_dir() { [ -d $AUTH/sessions ] || (umask 077; mkdir -p $AUTH/sessions $AUTH/fail); }

deny() { # message, seconds until the next attempt is taken
	hdr
	printf '{"error": "%s", "wait": %s}\n' "$1" "$2"
	exit 0
}

locked() { # counter file -> $wait: seconds it still locks, 0 if it does not
	end=0
	[ -r "$1" ] && read -r _ end < "$1"
	wait=$((end - now))
	[ $wait -gt 0 ] || wait=0
}

# One more failure in counter file $1. From the $2th in a row on, each one
# locks: 10 min, then 30 min every time -> $wait
strike() {
	cnt=0
	[ -r "$1" ] && read -r cnt _ < "$1"
	cnt=$((cnt + 1))
	case $((cnt - $2)) in
	-*) wait=0 ;;
	0) wait=600 ;;
	*) wait=1800 ;;
	esac
	echo "$cnt $((now + wait))" > "$1"
}

# $1 against the stored hash: hashed again with the salt of the stored one.
# Returns if it is right; otherwise the request ends here. Failures are
# counted per client address (locks from the 5th in a row) and over all
# clients that are not on the USB network (from the 20th: a client that
# changes its address); the USB network is not held up by the latter, so
# nobody on the Wi-Fi can lock the owner out there. While locked nothing is
# checked or counted. Under the lock, so requests in parallel cannot get
# more attempts than the counters allow.
cred_check() {
	auth_dir
	exec 9> $AUTH/lock
	flock 9
	now
	fa=${REMOTE_ADDR#[}; fa=${fa%]}; fa=${fa#::ffff:}
	case $fa in '' | *[!0-9A-Fa-f.:]*) fa=other ;; esac
	fa=$AUTH/fail/$fa
	locked "$fa"; w=$wait
	usb_client || { locked $AUTH/fail/all; [ $wait -le $w ] || w=$wait; }
	[ $w = 0 ] || deny "too many failed attempts" $w
	salt=${ahash#\$6\$}; salt=${salt%%\$*}
	h=$(printf '%s\n' "$1" | cryptpw -m sha512 -P 0 -S "$salt" 2>/dev/null)
	if [ -n "$1" ] && [ "$h" = "$ahash" ]; then
		rm -f "$fa" $AUTH/fail/all
		return 0
	fi
	strike "$fa" 5; w=$wait
	usb_client || { strike $AUTH/fail/all 20; [ $wait -le $w ] || w=$wait; }
	deny "wrong PIN or password" $w
}

# body: the PIN or password
login() {
	[ $scope != off ] || fail "no login is set"
	body_len 200
	b=$(head -c "$len")
	cred_check "${b%%
*}"
	for f in $AUTH/sessions/*; do	# those that ended
		rdv "$f" 0
		[ "$v" -gt "$now" ] 2>/dev/null || rm -f "$f"
	done
	session_new
	ok
}

logout() {
	session_id && rm -f "$AUTH/sessions/$sid"
	session_end
	ok
}

# Sets, changes or removes the login. body, one per line: the scope (off,
# wifi, all), pin or password, the current PIN or password, the new one.
# The current one is needed unless there is none or the browser is logged
# in; an empty new one keeps the current and only changes the scope. Every
# session ends; this browser gets a new one.
auth_set() {
	body_len 600
	b=$(head -c "$len")
	{ IFS= read -r nscope; IFS= read -r nkind; IFS= read -r cur; IFS= read -r new; } <<-EOF
	$b
	EOF
	case $nscope in off | wifi | all) ;; *) fail "bad scope" ;; esac
	[ $scope = off ] || session_ok || cred_check "$cur"
	if [ "$nscope" = off ]; then
		for k in auth auth_hash auth_kind; do
			lidar-feature unset webui $k >/dev/null 2>&1 || fail "cannot change the settings"
		done
		rm -rf $AUTH/sessions
		session_end
		ok
	fi
	if [ -n "$new" ]; then
		case $nkind in
		pin)
			case $new in *[!0-9]*) fail "a PIN has digits only" ;; esac
			[ ${#new} -ge 6 ] && [ ${#new} -le 64 ] || fail "a PIN needs at least 6 digits"
			;;
		password)
			case $new in *[![:print:]]*) new= ;; esac
			[ ${#new} -ge 10 ] && [ ${#new} -le 128 ] ||
				fail "a password needs at least 10 printable ASCII characters"
			;;
		*) fail "bad kind" ;;
		esac
		h=$(printf '%s\n' "$new" | cryptpw -m sha512 -P 0 2>/dev/null)
		printf '%s\n' "$h" | lidar-feature set webui auth_hash >/dev/null 2>&1 &&
			lidar-feature set webui auth_kind "$nkind" >/dev/null 2>&1 ||
			fail "cannot store the login"
	elif [ $scope = off ]; then
		fail "a PIN or password is needed"
	fi
	lidar-feature set webui auth "$nscope" >/dev/null 2>&1 || fail "cannot change the settings"
	rm -rf $AUTH/sessions
	session_new
	ok
}

# the server is reached by its address, never by a name: a.b.c.d[:port] or
# [IPv6][:port]
case $HTTP_HOST in
\[*) h=${HTTP_HOST#[}; h=${h%%]*} ;;
*) h=${HTTP_HOST%:*}; case $h in *[!0-9.]*) h= ;; esac ;;
esac
case $h in '' | *[!0-9A-Za-z:.%]*) fail "bad host" ;; esac

# QUERY_STRING: one command, e.g. "stats", "play=<id>", "upload&title=..."
q=${QUERY_STRING%%&*}
key=${q%%=*}
val=; [ "$key" != "$q" ] && val=${q#*=}
title=
case $QUERY_STRING in *'&title='*) title=${QUERY_STRING#*&title=}; title=${title%%&*} ;; esac

# With a login set, only "setup" (what the page needs to ask for it) and
# "login" are answered without a session
auth_load
case $key in
setup | login) ;;
*)
	if need_login && ! session_ok; then
		hdr
		printf '{"error": "login required", "login": true}\n'
		exit 0
	fi
	;;
esac

# downloads write their own headers, and these may set a cookie
case $key in file | fireos_export | fireos_image | data_export | login | logout | auth_set) ;; *) hdr ;; esac

case $key in
stats | player | songs | services | network | setup) ;;
wifi_scan | bt_scan | bt_devices | log | procs | system | settings | pending | ls | file | fireos | fireos_export | fireos_image | update | data_export | voice_key | voice | models) admin ;;
upload | wifi_connect | set | fireos_import | data_import | login | auth_set | assistant_say)
	[ "$REQUEST_METHOD" = POST ] && [ "$CONTENT_TYPE" = application/octet-stream ] ||
		fail "$key needs POST with application/octet-stream"
	case $key in upload | login) ;; *) admin ;; esac
	;;
*)
	[ "$REQUEST_METHOD" = POST ] && [ "$CONTENT_TYPE" = application/json ] ||
		fail "commands need POST with application/json"
	case $key in wifi_forget | bt_power | bt_pair | bt_forget | enable | disable | unset | reboot | voice_key_test | update_check | update_install | data_init | models_install) admin ;; esac
	;;
esac

case $key in
stats) stats ;;
player) player ;;
songs) songs ;;
services) services ;;
upload) upload ;;
play) valid_id "$val" && [ -e $LIB/$val.wav ] || fail "no such song"; send play "$val" ;;
pause | resume | stop | next | prev) send "$key" ;;
seek)
	case $val in '' | *[!0-9.]* | ?????????*) fail "bad position" ;; esac
	send seek "$val"
	;;
delete)
	valid_id "$val" && [ -e $LIB/$val.wav ] || fail "no such song"
	case $(player) in *"\"id\": \"$val\""*) [ -p $FIFO ] && echo stop > $FIFO ;; esac
	rm -f $LIB/$val.wav $LIB/$val.title $LIB/$val.duration
	ok
	;;
volume)
	case $val in '' | *[!0-9]* | ????*) fail "bad volume" ;; esac
	[ "$val" -le 100 ] || fail "bad volume"
	lidar-volume set "$val" >/dev/null 2>&1 || fail "volume service not running"
	ok
	;;
mute)
	case $val in
	1) lidar-volume mute >/dev/null 2>&1 || fail "volume service not running" ;;
	0) lidar-volume unmute >/dev/null 2>&1 || fail "volume service not running" ;;
	*) fail "bad mute" ;;
	esac
	ok
	;;
network) network ;;
wifi_scan) wifi_scan ;;
wifi_connect) wifi_connect ;;
wifi_forget)
	lidar-feature unset wifi ssid >/dev/null && lidar-feature unset wifi passphrase >/dev/null ||
		fail "cannot change the settings"
	lidar-wifi stop
	ok
	;;
bt_power)
	# LE first: bluetoothd turns it on, but may be restarting; a discovery
	# over both transports is rejected without it
	case $val in
	on)
		{ timeout 5 btmgmt le on && timeout 5 btmgmt power on; } >/dev/null 2>&1 ||
			fail "Bluetooth controller not available (service bluetooth)"
		;;
	off) timeout 5 btmgmt power off >/dev/null 2>&1 || fail "Bluetooth controller not available (service bluetooth)" ;;
	*) fail "bad power" ;;
	esac
	ok
	;;
bt_scan) bt_scan ;;
bt_devices) bt_devices ;;
bt_pair)
	case $val in '') a= ;; stop) a=stop ;; *) fail "bad pairing command" ;; esac
	lidar-bluetooth pair $a >/dev/null 2>&1 || fail "Bluetooth speaker not running (service bluetooth)"
	ok
	;;
bt_forget)
	case $val in
	[0-9A-F][0-9A-F]:[0-9A-F][0-9A-F]:[0-9A-F][0-9A-F]:[0-9A-F][0-9A-F]:[0-9A-F][0-9A-F]:[0-9A-F][0-9A-F]) ;;
	*) fail "bad address" ;;
	esac
	lidar-bluetooth forget "$val" >/dev/null 2>&1 || fail "cannot remove the phone"
	ok
	;;
log) klog ;;
procs) printf '{"text": %s}\n' "$(top -b -n 1 | head -n 80 | jtext)" ;;
system) system_info ;;
settings) settings ;;
pending) pending ;;
enable | disable)
	case $val in '' | *[!a-z0-9]*) fail "bad service" ;; esac
	msg=$(lidar-feature "$key" "$val" 2>/dev/null) || fail "cannot change $val"
	changed "$msg"
	;;
set) set_setting ;;
unset)
	setting_name
	msg=$(lidar-feature unset "$sf" "$sk" 2>/dev/null) || fail "unknown setting"
	changed "$msg"
	;;
ls) ls_dir ;;
file) get_file ;;
fireos) fireos_status ;;
fireos_export) fireos_export ;;
fireos_import) fireos_import ;;
fireos_image) fireos_image ;;
update) update_status ;;
update_check) update_check ;;
update_install) update_install ;;
data_init) data_init ;;
data_export) data_export ;;
data_import) data_import ;;
setup) setup_state ;;
login) login ;;
logout) logout ;;
auth_set) auth_set ;;
voice_key) voice_key ;;
voice_key_test) voice_key_test ;;
voice) voice_state ;;
assistant_say) assistant_say ;;
models) models_status ;;
models_install) models_install ;;
reboot)
	(sleep 1; reboot) >/dev/null 2>&1 &
	ok
	;;
*) fail "unknown request" ;;
esac

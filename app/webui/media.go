// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const airplayBus = "org.gnome.ShairportSync"
const remoteControl = airplayBus + ".RemoteControl"

var cmccReceiverPlaying atomic.Bool

// Keep receiver queries off the light ring's render loop. Metadata and
// position requests are only needed by the management page.
func followCMCCReceiverPlayback() {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var nextPublish time.Time
	for range ticker.C {
		sampled := time.Now()
		dlna := make(chan string, 1)
		go func() {
			state, err := transportCall("GetTransportInfo")
			value := ""
			if err == nil {
				switch state.State {
				case "PLAYING", "TRANSITIONING":
					value = "playing"
				case "PAUSED_PLAYBACK":
					value = "paused"
				}
			}
			dlna <- value
		}()
		var airplay, bluetooth string
		if bus, err := dbus.SystemBus(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
			playing := make(chan string, 1)
			go func() { playing <- airplayStatus(ctx, bus).State }()
			player, _ := bluetoothPlayer(ctx, bus)
			bluetooth = player.State
			if player.State == "ready" {
				pcm, _ := cmccBluetoothPlayback(ctx, bus, "")
				if pcm.running {
					bluetooth = "playing"
				}
			}
			airplay = <-playing
			cancel()
		}
		renderer := <-dlna
		active := renderer == "playing" || airplay == "playing" || bluetooth == "playing"
		active = followMusicFocus(sampled, active) || active
		if !active && model == "CMCC-SL1" {
			raw, err := panel("state")
			var local struct {
				Track  string
				Paused bool
			}
			active = err == nil && json.Unmarshal(raw, &local) == nil && local.Track != "" && !local.Paused
		}
		cmccReceiverPlaying.Store(active)
		if rustMixer {
			previous := int(s1Target.Load())
			target := s1Focus(previous, [5]string{"", airplay, renderer, bluetooth, currentMusic().State})
			if target != previous || sampled.After(nextPublish) {
				s1Target.Store(uint32(target))
				s1PublishTransport(target)
				nextPublish = sampled.Add(3 * time.Second)
			}
		}
	}
}

type receiver struct {
	State       string `json:"state"`
	Codec       string `json:"codec,omitempty"`
	SampleRate  uint32 `json:"sampleRate,omitempty"`
	Title       string `json:"title,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Lyrics      string `json:"lyrics,omitempty"`
	CanPrevious bool   `json:"canPrevious,omitempty"`
	CanNext     bool   `json:"canNext,omitempty"`
}

func airplayStatus(ctx context.Context, bus *dbus.Conn) receiver {
	obj := bus.Object(airplayBus, "/org/gnome/ShairportSync")
	var props map[string]dbus.Variant
	if err := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, remoteControl).Store(&props); err != nil {
		return receiver{State: "offline"}
	}
	r := receiver{State: "ready"}
	state, _ := props["PlayerState"].Value().(string)
	peer, _ := props["Client"].Value().(string)
	switch state {
	case "Playing", "Paused":
		r.State = strings.ToLower(state)
	case "Stopped":
		if peer != "" && read("/run/cmcc-play-key-airplay") == peer {
			r.State = "paused"
		}
	}
	if r.State == "playing" || r.State == "paused" {
		meta, _ := props["Metadata"].Value().(map[string]dbus.Variant)
		r.Title, _ = meta["xesam:title"].Value().(string)
		r.Mode, _ = props["StreamType"].Value().(string)
	}
	return r
}

func bluetoothPlayer(ctx context.Context, bus *dbus.Conn) (receiver, dbus.ObjectPath) {
	var objects bluetoothObjects
	if err := bus.Object("org.bluez", "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objects); err != nil {
		return receiver{State: "offline"}, ""
	}
	return selectBluetoothPlayer(objects, dbus.ObjectPath(read(bluetoothFocusFile)))
}

func selectBluetoothPlayer(objects bluetoothObjects, focus dbus.ObjectPath) (receiver, dbus.ObjectPath) {
	selected := receiver{State: "ready"}
	var selectedPath dbus.ObjectPath
	_, focused := objects[focus]
	for device, ifaces := range objects {
		if focused && device != focus {
			continue
		}
		control := ifaces["org.bluez.MediaControl1"]
		if control["Connected"].Value() != true {
			continue
		}
		path, _ := control["Player"].Value().(dbus.ObjectPath)
		p := objects[path]["org.bluez.MediaPlayer1"]
		state, _ := p["Status"].Value().(string)
		if state != "playing" && state != "paused" {
			if focused {
				// Some phones only expose AVRCP passthrough on the device.
				for _, entry := range objects {
					transport := entry["org.bluez.MediaTransport1"]
					if transport["Device"].Value() == device && transport["State"].Value() == "active" {
						return receiver{State: "playing"}, device
					}
				}
				return receiver{State: "paused"}, device
			}
			continue
		}
		if selectedPath != "" && (state == selected.State && path >= selectedPath || state == "paused" && selected.State == "playing") {
			continue
		}
		meta, _ := p["Track"].Value().(map[string]dbus.Variant)
		title, _ := meta["Title"].Value().(string)
		selected, selectedPath = receiver{State: state, Title: title}, path
	}
	return selected, selectedPath
}

const transportType = "urn:schemas-upnp-org:service:AVTransport:1"

var rendererHTTP = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 1, IdleConnTimeout: 10 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type transportReply struct {
	State   string `xml:"Body>GetTransportInfoResponse>CurrentTransportState"`
	Meta    string `xml:"Body>GetPositionInfoResponse>TrackMetaData"`
	Actions string `xml:"Body>GetCurrentTransportActionsResponse>Actions"`
}

func (r *receiver) readTrackMeta(meta string) {
	var didl struct {
		Item struct {
			Title   string   `xml:"title"`
			Artists []string `xml:"artist"`
			Creator string   `xml:"creator"`
			Lyrics  string   `xml:"lyrics"`
		} `xml:"item"`
	}
	if meta == "" || xml.Unmarshal([]byte(meta), &didl) != nil {
		return
	}
	r.Title = strings.TrimSpace(didl.Item.Title)
	var artists []string
	for _, artist := range didl.Item.Artists {
		if name := strings.TrimSpace(artist); name != "" {
			artists = append(artists, name)
		}
	}
	r.Artist = strings.Join(artists, " / ")
	if r.Artist == "" {
		r.Artist = strings.TrimSpace(didl.Item.Creator)
	}
	text := strings.TrimSpace(didl.Item.Lyrics)
	if !strings.HasPrefix(strings.ToLower(text), "http:") && !strings.HasPrefix(strings.ToLower(text), "https:") {
		r.Lyrics = text
	}
}

func rendererAddress() (string, error) {
	if path := os.Getenv("CMCC_DLNA_ADDR_FILE"); path != "" {
		if address := net.ParseIP(read(path)).To4(); address != nil {
			return address.String(), nil
		}
		return "", errors.New("DLNA receiver is offline")
	}
	nic, err := net.InterfaceByName("wlan0")
	if err != nil {
		return "", err
	}
	addrs, err := nic.Addrs()
	if err != nil {
		return "", err
	}
	for _, addr := range addrs {
		ip, _, _ := net.ParseCIDR(addr.String())
		if ip.To4() != nil {
			return ip.String(), nil
		}
	}
	return "", errors.New("no Wi-Fi address")
}

// Only contact the board's own renderer.
func transportCall(action string) (transportReply, error) {
	var reply transportReply
	host, err := rendererAddress()
	if err != nil {
		return reply, err
	}
	args := "<InstanceID>0</InstanceID>"
	if action == "Play" {
		args += "<Speed>1</Speed>"
	}
	msg := `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` + action + ` xmlns:u="` + transportType + `">` + args + "</u:" + action + "></s:Body></s:Envelope>"
	timeout := 4 * time.Second
	if strings.HasPrefix(action, "Get") {
		timeout = 850 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+net.JoinHostPort(host, "49494")+"/upnp/control/rendertransport1", strings.NewReader(msg))
	if err != nil {
		return reply, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+transportType+"#"+action+`"`)
	resp, err := rendererHTTP.Do(req)
	if err != nil {
		return reply, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return reply, errors.New("DLNA transport request failed")
	}
	err = xml.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&reply)
	return reply, err
}

func dlnaStatus() receiver {
	if !exists("/opt/cmcc-dlna/service") {
		return receiver{State: "absent"}
	}
	info, err := transportCall("GetTransportInfo")
	if err != nil {
		return receiver{State: "offline"}
	}
	r := receiver{State: "ready"}
	switch info.State {
	case "PLAYING":
		r.State = "playing"
	case "PAUSED_PLAYBACK":
		r.State = "paused"
	case "TRANSITIONING":
		return receiver{State: "loading"}
	default:
		return r
	}
	if position, err := transportCall("GetPositionInfo"); err == nil {
		r.readTrackMeta(position.Meta)
	}
	if reply, err := transportCall("GetCurrentTransportActions"); err == nil {
		for _, action := range strings.Split(reply.Actions, ",") {
			switch strings.ToUpper(strings.TrimSpace(action)) {
			case "NEXT":
				r.CanNext = true
			case "PREVIOUS":
				r.CanPrevious = true
			}
		}
	}
	return r
}

func mediaStatus() map[string]receiver {
	// The three receivers may reply independently, including when one is stalled.
	dlna := make(chan receiver, 1)
	go func() { dlna <- dlnaStatus() }()
	media := map[string]receiver{"airplay": {State: "offline"}, "bluetooth": {State: "offline"}}
	if bus, err := dbus.SystemBus(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		defer cancel()
		airplay := make(chan receiver, 1)
		go func() { airplay <- airplayStatus(ctx, bus) }()
		player, path := bluetoothPlayer(ctx, bus)
		media["bluetooth"] = withBluetoothFormat(player, path)
		media["airplay"] = <-airplay
	}
	media["dlna"] = <-dlna
	return media
}

func remotePlayback(name, action string) error {
	if name == "dlna" {
		_, err := transportCall(action)
		return err
	}
	bus, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	switch name {
	case "airplay":
		obj := bus.Object(airplayBus, "/org/gnome/ShairportSync")
		var peer dbus.Variant
		if err := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, remoteControl, "Client").Store(&peer); err != nil {
			return err
		}
		if err := obj.CallWithContext(ctx, remoteControl+"."+action, 0).Err; err != nil {
			return err
		}
		if action == "Play" || action == "Stop" {
			os.Remove("/run/cmcc-play-key-airplay")
		} else if id, ok := peer.Value().(string); action == "Pause" && ok && id != "" {
			return os.WriteFile("/run/cmcc-play-key-airplay", []byte(id), 0600)
		}
		return nil
	case "bluetooth":
		_, path := bluetoothPlayer(ctx, bus)
		if path != "" {
			iface := "org.bluez.MediaPlayer1"
			if !strings.Contains(string(path), "/player") {
				iface = "org.bluez.MediaControl1"
			}
			return bus.Object("org.bluez", path).CallWithContext(ctx, iface+"."+action, 0).Err
		}
	}
	return errors.New("no active receiver")
}

// S1 Speaker OS omits CONFIG_SND_VERBOSE_PROCFS. Use the same 10 ms
// array frames as /api/voice, even when no ALSA status file exists.
func s1MicrophoneStatus(fresh, present bool) string {
	if fresh {
		return "capturing"
	}
	if present {
		return "ready"
	}
	return "absent"
}

func microphoneStatus() string {
	capture := "/proc/asound/card0/pcm0c/sub0/status"
	switch model {
	case "CMCC-S1":
		cmccArray.Lock()
		fresh := time.Since(cmccArray.last) < time.Second
		cmccArray.Unlock()
		return s1MicrophoneStatus(fresh, exists("/dev/snd/pcmC0D1c") || exists("/proc/asound/CMCCS1/pcm1c/sub0/status"))
	case miniModel:
		capture = "/proc/asound/card0/pcm1c/sub0/status"
	default:
		if !exists("/sys/bus/i2c/drivers/sl1-es7210/0-0040") || !exists("/sys/bus/i2c/drivers/sl1-es7210/0-0043") {
			return "absent"
		}
	}
	pcm := read(capture)
	if pcm == "" {
		return "absent"
	}
	if strings.Contains(pcm, "RUNNING") {
		return "capturing"
	}
	return "ready"
}

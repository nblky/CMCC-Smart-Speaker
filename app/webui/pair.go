// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const speakerDBusRoot dbus.ObjectPath = "/org/cmcc/speaker"
const agentPath = speakerDBusRoot + "/pair"
const adapterPath dbus.ObjectPath = "/org/bluez/hci0"
const agentIF = "org.bluez.Agent1"

var pairing struct {
	sync.Mutex
	current *pairAgent
	rearmS1 bool
}
var passDigits = regexp.MustCompile("^[0-9]{1,6}$")

type pairPrompt struct{ ID, Kind, Code, Device string }
type pairAnswer struct {
	yes  bool
	code string
}
type pairAgent struct {
	stop     chan struct{}
	conn     *dbus.Conn
	owner    string
	mu       sync.Mutex
	prompt   pairPrompt
	answer   chan pairAnswer
	accepted dbus.ObjectPath
}

func (a *pairAgent) object(path dbus.ObjectPath) dbus.BusObject {
	return a.conn.Object("org.bluez", path)
}
func rejected() *dbus.Error {
	return dbus.NewError("org.bluez.Error.Rejected", []interface{}{"Pairing request expired or declined"})
}
func (a *pairAgent) ask(s dbus.Sender, d dbus.ObjectPath, kind, code string) (string, *dbus.Error) {
	if string(s) != a.owner || !strings.HasPrefix(string(d), string(adapterPath)+"/dev_") {
		return "", rejected()
	}
	name := strings.ReplaceAll(strings.TrimPrefix(string(d), string(adapterPath)+"/dev_"), "_", ":")
	if alias, e := a.object(d).GetProperty("org.bluez.Device1.Alias"); e == nil {
		if v, ok := alias.Value().(string); ok && v != "" {
			name = v + " (" + name + ")"
		}
	}
	prompt := pairPrompt{randomID(), kind, code, name}
	ch := make(chan pairAnswer, 1)
	a.mu.Lock()
	if a.answer != nil {
		a.mu.Unlock()
		return "", rejected()
	}
	a.prompt = prompt
	a.answer = ch
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.prompt.ID == prompt.ID {
			a.answer = nil
			a.prompt = pairPrompt{}
		}
		a.mu.Unlock()
	}()
	select {
	case reply := <-ch:
		if reply.yes {
			a.mu.Lock()
			a.accepted = d
			a.mu.Unlock()
			return reply.code, nil
		}
	case <-time.After(55 * time.Second):
	case <-a.conn.Context().Done():
	}
	return "", rejected()
}
func (a *pairAgent) RequestConfirmation(s dbus.Sender, d dbus.ObjectPath, k uint32) *dbus.Error {
	_, e := a.ask(s, d, "confirm", fmt.Sprintf("%06d", k))
	return e
}
func (a *pairAgent) RequestAuthorization(s dbus.Sender, d dbus.ObjectPath) *dbus.Error {
	_, e := a.ask(s, d, "authorize", "")
	return e
}
func (a *pairAgent) RequestPinCode(s dbus.Sender, d dbus.ObjectPath) (string, *dbus.Error) {
	return a.ask(s, d, "pin", "")
}
func (a *pairAgent) RequestPasskey(s dbus.Sender, d dbus.ObjectPath) (uint32, *dbus.Error) {
	v, e := a.ask(s, d, "passkey", "")
	if e != nil {
		return 0, e
	}
	n, _ := strconv.ParseUint(v, 10, 32)
	return uint32(n), nil
}
func (a *pairAgent) AuthorizeService(s dbus.Sender, d dbus.ObjectPath, uuid string) *dbus.Error {
	if string(s) != a.owner {
		return rejected()
	}
	switch strings.ToLower(uuid) {
	case "0000110a-0000-1000-8000-00805f9b34fb",
		"0000110b-0000-1000-8000-00805f9b34fb",
		"0000110c-0000-1000-8000-00805f9b34fb",
		"0000110d-0000-1000-8000-00805f9b34fb",
		"0000110e-0000-1000-8000-00805f9b34fb":
	default:
		return rejected()
	}
	a.mu.Lock()
	allowed := d == a.accepted
	a.mu.Unlock()
	if !allowed {
		return a.RequestAuthorization(s, d)
	}
	return nil
}
func (a *pairAgent) Cancel(s dbus.Sender) *dbus.Error {
	if string(s) != a.owner {
		return rejected()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.answer != nil {
		select {
		case a.answer <- pairAnswer{}:
		default:
		}
	}
	return nil
}
func (a *pairAgent) Release(s dbus.Sender) *dbus.Error { return a.Cancel(s) }

func setBluetoothPower(enabled bool) error {
	if !radioMu.TryLock() {
		return errors.New("radio busy")
	}
	defer radioMu.Unlock()
	previous, _ := command(2, "hciconfig", "hci0")
	return applyBluetoothPower(enabled, strings.Contains(previous, "UP RUNNING"))
}

func toggleCMCCBluetoothPower() error {
	if !radioMu.TryLock() {
		return errors.New("radio busy")
	}
	defer radioMu.Unlock()
	state, err := command(2, "hciconfig", "hci0")
	if err != nil {
		return err
	}
	enabled := strings.Contains(state, "UP RUNNING")
	return applyBluetoothPower(!enabled, enabled)
}

func applyBluetoothPower(enabled, wasEnabled bool) error {
	if model == "CMCC-SL1" || model == miniModel {
		power := "off"
		if enabled {
			power = "on"
		}
		if _, err := command(12, "bluetoothctl", "power", power); err != nil {
			return fmt.Errorf("set %s Bluetooth power %s: %w", model, power, err)
		}
		if !enabled {
			stopCMCCImprov()
		}
		if model == miniModel && wasEnabled != enabled {
			if enabled {
				playCMCCPrompt("bluetooth_opened")
			} else {
				playCMCCPrompt("bluetooth_closed")
			}
		}
		return nil
	}
	arg := "down"
	if enabled {
		arg = "up"
	}
	if _, err := command(12, "hciconfig", "hci0", arg); err != nil {
		return err
	}
	if enabled {
		name := btName()
		var err error
		if model == "CMCC-S1" {
			_, err = command(4, "bluetoothctl", "system-alias", name)
		} else {
			_, err = command(4, "hciconfig", "hci0", "name", name)
		}
		if err != nil {
			return err
		}
		if !wasEnabled {
			playCMCCPrompt("bluetooth_opened")
		}
	} else if model == "CMCC-S1" {
		stopCMCCImprov()
	}
	return nil
}

// On S1, use interlaced page scans while the phone can discover the speaker.
// Older BlueZ builds can still pair with their default scan parameters.
func setPairingScan(mode string) {
	if model != "CMCC-S1" {
		return
	}
	if _, err := command(2, "bluetoothctl", "mgmt.fast-conn", mode); err != nil {
		log.Printf("CMCC Bluetooth fast-connectable %s: %v", mode, err)
	}
}

func openPairWindow() error {
	pairing.Lock()
	defer pairing.Unlock()
	if pairing.current != nil {
		return nil
	}
	if model == "CMCC-S1" && pairing.rearmS1 {
		if _, err := command(12, "/etc/init.d/S52cmcc-bluetooth-audio", "rearm"); err != nil {
			return fmt.Errorf("reinitialize Bluetooth pairing: %w", err)
		}
		pairing.rearmS1 = false
	}
	conn, e := dbus.ConnectSystemBus()
	if e != nil {
		return e
	}
	a := &pairAgent{conn: conn, stop: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	e = conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, "org.bluez").Store(&a.owner)
	if e == nil {
		e = conn.Export(a, agentPath, agentIF)
	}
	manager := a.object("/org/bluez")
	adapter := a.object(adapterPath)
	if e == nil {
		e = manager.CallWithContext(ctx, "org.bluez.AgentManager1.RegisterAgent", 0, agentPath, "KeyboardDisplay").Err
	}
	if e == nil {
		e = manager.CallWithContext(ctx, "org.bluez.AgentManager1.RequestDefaultAgent", 0, agentPath).Err
	}
	if e == nil {
		e = adapter.SetProperty("org.bluez.Adapter1.Pairable", dbus.MakeVariant(true))
	}
	if e == nil {
		setPairingScan("on")
		e = adapter.SetProperty("org.bluez.Adapter1.Discoverable", dbus.MakeVariant(true))
		if e != nil {
			setPairingScan("off")
		}
	}
	if e != nil {
		adapter.SetProperty("org.bluez.Adapter1.Pairable", dbus.MakeVariant(false))
		conn.Close()
		return e
	}
	pairing.current = a
	playCMCCPrompt("bluetooth_pairing")
	go a.finishWindow()
	return nil
}
func (a *pairAgent) finishWindow() {
	deadline := time.Now().Add(120 * time.Second)
loop:
	for time.Now().Before(deadline) {
		select {
		case <-a.stop:
			break loop
		case <-time.After(time.Second):
		}
		a.mu.Lock()
		device := a.accepted
		a.mu.Unlock()
		if device != "" {
			obj := a.object(device)
			if paired, e := obj.GetProperty("org.bluez.Device1.Paired"); e == nil && paired.Value() == true {
				if obj.SetProperty("org.bluez.Device1.Trusted", dbus.MakeVariant(true)) == nil {
					break
				}
			}
		}
	}
	pairing.Lock()
	defer pairing.Unlock()
	adapter := a.object(adapterPath)
	adapter.SetProperty("org.bluez.Adapter1.Discoverable", dbus.MakeVariant(false))
	adapter.SetProperty("org.bluez.Adapter1.Pairable", dbus.MakeVariant(false))
	setPairingScan("off")
	a.conn.Close()
	pairing.current = nil
}
func pairStatus() map[string]interface{} {
	pairing.Lock()
	defer pairing.Unlock()
	a := pairing.current
	if a == nil {
		return map[string]interface{}{"open": false}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]interface{}{"open": true, "prompt": a.prompt}
}
func answerPair(in input) error {
	pairing.Lock()
	defer pairing.Unlock()
	a := pairing.current
	if a == nil {
		return errors.New("pairing window has ended")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.answer == nil || in.ID != a.prompt.ID || in.Value == nil || (*in.Value != 0 && *in.Value != 1) {
		return errors.New("pairing request has expired")
	}
	yes := *in.Value == 1
	if yes && a.prompt.Kind == "passkey" && !passDigits.MatchString(in.Password) {
		return errors.New("enter 1–6 digits")
	}
	if yes && a.prompt.Kind == "pin" && (len(in.Password) == 0 || len(in.Password) > 16 || !validName(in.Password)) {
		return errors.New("enter the PIN shown on the phone (up to 16 bytes)")
	}
	select {
	case a.answer <- pairAnswer{yes, in.Password}:
		return nil
	default:
		return errors.New("already answered")
	}
}

func stopPairWindow() {
	pairing.Lock()
	defer pairing.Unlock()
	if a := pairing.current; a != nil {
		select {
		case a.stop <- struct{}{}:
		default:
		}
	}
}

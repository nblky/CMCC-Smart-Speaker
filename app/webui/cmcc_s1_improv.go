// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	improvUUIDPrefix = "00467768-6228-2272-4663-27747826800"
	improvDataUUID   = "00004677-0000-1000-8000-00805f9b34fb"
	improvRoot       = dbus.ObjectPath("/org/cmcc/s1/improv")
	improvService    = improvRoot + "/service"
	improvAdvert     = improvRoot + "/advertisement"
	bluezGattService = "org.bluez.GattService1"
	bluezGattChar    = "org.bluez.GattCharacteristic1"
	bluezLEAdvert    = "org.bluez.LEAdvertisement1"
	dbusProperties   = "org.freedesktop.DBus.Properties"

	improvAuthorized   byte = 2
	improvProvisioning byte = 3
	improvProvisioned  byte = 4
	improvWiFiCommand  byte = 1
	improvCapabilities byte = 0
	improvMaxPacket         = 3 + 2 + 32 + 64
	improvWindow            = 2 * time.Minute
)

var s1Improv struct {
	sync.Mutex
	active      *improvSession
	advertising atomic.Bool
}

type improvProperties map[string]dbus.Variant
type improvObjects map[dbus.ObjectPath]map[string]improvProperties

type improvSession struct {
	sync.Mutex
	bus        *dbus.Conn
	owner      dbus.Sender
	name       string
	objects    improvObjects
	state      byte
	closed     bool
	timeout    *time.Timer
	deadline   time.Time
	packet     improvPacket
	appReady   bool
	advertised bool
}

func improvCharPath(id byte) dbus.ObjectPath {
	return improvService + dbus.ObjectPath("/char"+string(id+'0'))
}

func improvServiceData(state byte) map[string]dbus.Variant {
	return map[string]dbus.Variant{
		improvDataUUID: dbus.MakeVariant([]byte{state, improvCapabilities, 0, 0, 0, 0}),
	}
}

type improvPropertyObject struct {
	session *improvSession
	path    dbus.ObjectPath
}

func (p improvPropertyObject) GetAll(iface string) (improvProperties, *dbus.Error) {
	p.session.Lock()
	defer p.session.Unlock()
	properties := p.session.objects[p.path][iface]
	result := make(improvProperties, len(properties))
	for key, value := range properties {
		result[key] = value
	}
	return result, nil
}

func (p improvPropertyObject) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	properties, _ := p.GetAll(iface)
	if value, ok := properties[name]; ok {
		return value, nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
}

type improvApplication struct{ session *improvSession }

func (a improvApplication) GetManagedObjects() (improvObjects, *dbus.Error) {
	a.session.Lock()
	defer a.session.Unlock()
	result := make(improvObjects)
	for path, interfaces := range a.session.objects {
		if path == improvAdvert {
			continue
		}
		result[path] = make(map[string]improvProperties, len(interfaces))
		for iface, properties := range interfaces {
			result[path][iface] = make(improvProperties, len(properties))
			for key, value := range properties {
				result[path][iface][key] = value
			}
		}
	}
	return result, nil
}

type improvAdvertisement struct{ session *improvSession }

func (a improvAdvertisement) Release(sender dbus.Sender) *dbus.Error {
	if sender == a.session.owner {
		go a.session.close()
	}
	return nil
}

type improvCharacteristic struct {
	session *improvSession
	id      byte
}

func (c improvCharacteristic) ReadValue(options map[string]dbus.Variant) ([]byte, *dbus.Error) {
	offset, _ := options["offset"].Value().(uint16)
	c.session.Lock()
	defer c.session.Unlock()
	value, _ := c.session.objects[improvCharPath(c.id)][bluezGattChar]["Value"].Value().([]byte)
	if int(offset) > len(value) {
		return nil, dbus.NewError("org.bluez.Error.InvalidOffset", nil)
	}
	return value[offset:], nil
}

func (c improvCharacteristic) StartNotify() *dbus.Error { return nil }
func (c improvCharacteristic) StopNotify() *dbus.Error  { return nil }

func (c improvCharacteristic) WriteValue(sender dbus.Sender, chunk []byte, options map[string]dbus.Variant) *dbus.Error {
	if c.id != 3 || sender != c.session.owner {
		return dbus.NewError("org.bluez.Error.NotPermitted", nil)
	}
	if preparing, _ := options["prepare-authorize"].Value().(bool); preparing {
		return nil
	}
	peer, _ := options["device"].Value().(dbus.ObjectPath)
	offset, _ := options["offset"].Value().(uint16)
	c.session.receive(peer, int(offset), chunk)
	return nil
}

func (s *improvSession) export() error {
	s.objects = improvObjects{
		improvService: {bluezGattService: {
			"UUID": dbus.MakeVariant(improvUUIDPrefix + "0"), "Primary": dbus.MakeVariant(true),
		}},
		improvAdvert: {bluezLEAdvert: {
			"Type":         dbus.MakeVariant("peripheral"),
			"ServiceUUIDs": dbus.MakeVariant([]string{improvUUIDPrefix + "0"}),
			"ServiceData":  dbus.MakeVariant(improvServiceData(s.state)),
			"LocalName":    dbus.MakeVariant(s.name),
		}},
	}
	for _, entry := range []struct {
		id    byte
		value []byte
		flags []string
	}{
		{1, []byte{s.state}, []string{"read", "notify"}},
		{2, []byte{0}, []string{"read", "notify"}},
		{3, []byte{}, []string{"write", "write-without-response"}},
		{4, []byte{}, []string{"read", "notify"}},
		{5, []byte{improvCapabilities}, []string{"read"}},
	} {
		path := improvCharPath(entry.id)
		s.objects[path] = map[string]improvProperties{bluezGattChar: {
			"UUID":    dbus.MakeVariant(improvUUIDPrefix + string('0'+entry.id)),
			"Service": dbus.MakeVariant(improvService),
			"Flags":   dbus.MakeVariant(entry.flags),
			"Value":   dbus.MakeVariant(entry.value),
		}}
	}
	for path := range s.objects {
		if err := s.bus.Export(improvPropertyObject{s, path}, path, dbusProperties); err != nil {
			return err
		}
	}
	for id := byte(1); id <= 5; id++ {
		if err := s.bus.Export(improvCharacteristic{s, id}, improvCharPath(id), bluezGattChar); err != nil {
			return err
		}
	}
	if err := s.bus.Export(improvAdvertisement{s}, improvAdvert, bluezLEAdvert); err != nil {
		return err
	}
	return s.bus.Export(improvApplication{s}, improvRoot, "org.freedesktop.DBus.ObjectManager")
}

func startS1Improv() error {
	s1Improv.Lock()
	defer s1Improv.Unlock()
	if s1Improv.active != nil {
		return nil
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	s := &improvSession{bus: bus, state: improvAuthorized, name: s1DefaultReceiverName()}
	if err := s.register(); err != nil {
		s.unregister()
		return err
	}
	s1Improv.active = s
	s1Improv.advertising.Store(true)
	s.Lock()
	s.armTimeout()
	s.Unlock()
	log.Printf("%s Improv BLE authorization window opened", model)
	return nil
}

func (s *improvSession) register() error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var owner string
	if err := s.bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, "org.bluez").Store(&owner); err != nil {
		return err
	}
	s.owner = dbus.Sender(owner)
	if err := s.export(); err != nil {
		return err
	}
	adapter := s.bus.Object(owner, adapterPath)
	var powered dbus.Variant
	if err := adapter.CallWithContext(ctx, dbusProperties+".Get", 0, "org.bluez.Adapter1", "Powered").Store(&powered); err != nil {
		return err
	}
	if powered.Value() != true {
		if model != "CMCC-SL1" {
			return errors.New("Bluetooth is off")
		}
		if err := adapter.CallWithContext(ctx, dbusProperties+".Set", 0, "org.bluez.Adapter1", "Powered", dbus.MakeVariant(true)).Err; err != nil {
			return fmt.Errorf("power Bluetooth for Improv: %w", err)
		}
		defer func() {
			if !s.advertised {
				restoreCtx, restoreCancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer restoreCancel()
				if err := adapter.CallWithContext(restoreCtx, dbusProperties+".Set", 0, "org.bluez.Adapter1", "Powered", dbus.MakeVariant(false)).Err; err != nil {
					log.Printf("%s Bluetooth power restore: %v", model, err)
				}
			}
		}()
	}
	if err := adapter.CallWithContext(ctx, "org.bluez.GattManager1.RegisterApplication", 0, improvRoot, improvProperties{}).Err; err != nil {
		return err
	}
	s.appReady = true
	err := adapter.CallWithContext(ctx, "org.bluez.LEAdvertisingManager1.RegisterAdvertisement", 0, improvAdvert, improvProperties{}).Err
	if failure, ok := err.(dbus.Error); ok && failure.Name == "org.bluez.Error.Failed" && model == "CMCC-S1" &&
		s.recoverAdvertising(adapter) == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = adapter.CallWithContext(ctx, "org.bluez.LEAdvertisingManager1.RegisterAdvertisement", 0, improvAdvert, improvProperties{}).Err
	}
	s.advertised = err == nil
	return err
}

// On the RTL8723DS BlueZ can fail to restart advertising until the
// controller is cycled. Only do so while it has no active connections.
func (s *improvSession) recoverAdvertising(adapter dbus.BusObject) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	err := s.bus.Object(string(s.owner), "/").
		CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objects)
	if err != nil {
		return err
	}
	for _, interfaces := range objects {
		device := interfaces["org.bluez.Device1"]
		if device["Adapter"].Value() == adapterPath && device["Connected"].Value() == true {
			return errors.New("Bluetooth has an active connection")
		}
	}
	const power = "org.bluez.Adapter1"
	if err := adapter.CallWithContext(ctx, dbusProperties+".Set", 0, power, "Powered", dbus.MakeVariant(false)).Err; err != nil {
		return err
	}
	time.Sleep(time.Second)
	// Power restoration gets its own deadline once the adapter is off.
	onCtx, cancelOn := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelOn()
	return adapter.CallWithContext(onCtx, dbusProperties+".Set", 0, power, "Powered", dbus.MakeVariant(true)).Err
}

func (s *improvSession) unregister() {
	defer s.bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	adapter := s.bus.Object(string(s.owner), adapterPath)
	if s.advertised {
		adapter.CallWithContext(ctx, "org.bluez.LEAdvertisingManager1.UnregisterAdvertisement", 0, improvAdvert)
	}
	if s.appReady {
		adapter.CallWithContext(ctx, "org.bluez.GattManager1.UnregisterApplication", 0, improvRoot)
	}
}

func (s *improvSession) close() {
	s1Improv.Lock()
	defer s1Improv.Unlock()
	if s1Improv.active != s {
		return
	}
	s.Lock()
	s.closed = true
	s.packet.clear()
	if s.timeout != nil {
		s.timeout.Stop()
	}
	s.Unlock()
	s.unregister()
	s1Improv.active = nil
	s1Improv.advertising.Store(false)
}

func stopS1Improv() {
	s1Improv.Lock()
	active := s1Improv.active
	s1Improv.Unlock()
	if active != nil {
		active.close()
	}
}

func (s *improvSession) armTimeout() {
	if s.timeout != nil {
		s.timeout.Stop()
	}
	s.deadline = time.Now().Add(improvWindow)
	s.timeout = time.AfterFunc(improvWindow, func() {
		s.Lock()
		expired := !s.closed && s.state == improvAuthorized && !time.Now().Before(s.deadline)
		if expired {
			s.closed = true
		}
		s.Unlock()
		if expired {
			s.close()
		}
	})
}

func (s *improvSession) setProperty(path dbus.ObjectPath, iface, name string, data any) {
	value := dbus.MakeVariant(data)
	s.objects[path][iface][name] = value
	_ = s.bus.Emit(path, dbusProperties+".PropertiesChanged", iface, improvProperties{name: value}, []string{})
}

func (s *improvSession) setValue(id byte, value []byte) {
	s.setProperty(improvCharPath(id), bluezGattChar, "Value", value)
}

func (s *improvSession) setState(state byte) {
	s.state = state
	s.setValue(1, []byte{state})
	s.setProperty(improvAdvert, bluezLEAdvert, "ServiceData", improvServiceData(state))
}

func (s *improvSession) receive(peer dbus.ObjectPath, offset int, data []byte) {
	s.Lock()
	defer s.Unlock()
	if s.closed || s.state != improvAuthorized {
		return
	}
	packet, err := s.packet.append(peer, offset, data)
	if err != nil {
		s.setValue(2, []byte{1})
	} else if packet != nil {
		defer clear(packet)
		s.setValue(2, []byte{0})
		switch packet[0] {
		case improvWiFiCommand:
			ssid, password, err := improvWiFiCredentials(packet[2 : len(packet)-1])
			if err != nil {
				s.setValue(2, []byte{1})
				return
			}
			if !radioMu.TryLock() {
				s.setValue(2, []byte{3})
				return
			}
			if s.timeout != nil {
				s.timeout.Stop()
			}
			s.setState(improvProvisioning)
			go s.provision(ssid, password)
		default:
			s.setValue(2, []byte{2})
		}
	}
}

func (s *improvSession) provision(ssid, password string) {
	err := switchWifi(ssid, password)
	radioMu.Unlock()
	s.Lock()
	defer s.Unlock()
	if s.closed {
		return
	}
	if err != nil {
		s.setValue(2, []byte{3})
		s.setState(improvAuthorized)
		s.armTimeout()
		playS1Prompt("net_failed")
		return
	}
	// A successful result without a redirect URL fits the default ATT MTU.
	s.setValue(4, []byte{improvWiFiCommand, 0, improvWiFiCommand})
	s.setState(improvProvisioned)
	time.AfterFunc(4*time.Second, s.close)
	playS1Prompt("net_connected")
}

type improvPacket struct {
	peer dbus.ObjectPath
	data []byte
	at   time.Time
}

func (p *improvPacket) clear() {
	clear(p.data)
	*p = improvPacket{}
}

// Both streamed GATT writes and reliable writes with explicit offsets are
// accepted. Chunks from different connections may not share a packet.
func (p *improvPacket) append(peer dbus.ObjectPath, offset int, chunk []byte) ([]byte, error) {
	now := time.Now()
	if p.peer != peer || now.Sub(p.at) > 5*time.Second {
		p.clear()
	}
	if len(chunk) == 0 || (offset != 0 && offset != len(p.data)) || len(p.data)+len(chunk) > improvMaxPacket {
		p.clear()
		return nil, errors.New("invalid Improv write")
	}
	p.peer, p.at = peer, now
	p.data = append(p.data, chunk...)
	if len(p.data) < 2 {
		return nil, nil
	}
	size := int(p.data[1]) + 3
	if size > improvMaxPacket || len(p.data) > size {
		p.clear()
		return nil, errors.New("invalid Improv packet length")
	}
	if len(p.data) < size {
		return nil, nil
	}
	if improvChecksum(p.data[:size-1]) != p.data[size-1] {
		p.clear()
		return nil, errors.New("invalid Improv checksum")
	}
	packet := p.data
	*p = improvPacket{}
	return packet, nil
}

func improvChecksum(packet []byte) byte {
	var sum byte
	for _, value := range packet {
		sum += value
	}
	return sum
}

func improvWiFiCredentials(data []byte) (ssid, password string, err error) {
	if len(data) < 2 || int(data[0])+1 >= len(data) {
		return "", "", errors.New("invalid Improv credentials")
	}
	endSSID := int(data[0]) + 1
	if len(data) != endSSID+1+int(data[endSSID]) {
		return "", "", errors.New("invalid Improv credentials")
	}
	ssid, password = string(data[1:endSSID]), string(data[endSSID+1:])
	return ssid, password, checkProfile(ssid, password)
}

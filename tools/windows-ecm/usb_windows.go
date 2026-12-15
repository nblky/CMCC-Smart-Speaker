// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winUSB          = windows.NewLazySystemDLL("winusb.dll")
	initialize      = winUSB.NewProc("WinUsb_Initialize")
	freeUSB         = winUSB.NewProc("WinUsb_Free")
	getAssociated   = winUSB.NewProc("WinUsb_GetAssociatedInterface")
	getDescriptor   = winUSB.NewProc("WinUsb_GetDescriptor")
	setAlt          = winUSB.NewProc("WinUsb_SetCurrentAlternateSetting")
	controlTransfer = winUSB.NewProc("WinUsb_ControlTransfer")
	setPipePolicy   = winUSB.NewProc("WinUsb_SetPipePolicy")
	readPipe        = winUSB.NewProc("WinUsb_ReadPipe")
	writePipe       = winUSB.NewProc("WinUsb_WritePipe")
)

type usbLink struct {
	file          windows.Handle
	control, data uintptr
	cfg           ecmConfig
	local         mac
	writes        sync.Mutex
}

func (u *usbLink) close() {
	if u.data != 0 {
		setAlt.Call(u.data, 0)
		freeUSB.Call(u.data)
	}
	if u.control != 0 {
		freeUSB.Call(u.control)
	}
	windows.CloseHandle(u.file)
}

func openUSB(path string) (*usbLink, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	file, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	u := &usbLink{file: file}
	if err := u.setup(); err != nil {
		u.close()
		return nil, err
	}
	return u, nil
}

func (u *usbLink) descriptor(kind, index, language uintptr) ([]byte, error) {
	buf := make([]byte, 4096)
	if kind == 3 {
		buf = buf[:255]
	}
	var n uint32
	ok, _, err := getDescriptor.Call(u.control, kind, index, language, uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 {
		return nil, fmt.Errorf("USB descriptor %d/%d: %w", kind, index, err)
	}
	return buf[:n], nil
}

func (u *usbLink) setup() error {
	ok, _, err := initialize.Call(uintptr(u.file), uintptr(unsafe.Pointer(&u.control)))
	if ok == 0 {
		return fmt.Errorf("WinUsb_Initialize: %w", err)
	}
	config, err := u.descriptor(2, 0, 0)
	if err != nil {
		return err
	}
	u.cfg, err = parseConfig(config)
	if err != nil {
		return err
	}
	d, err := u.descriptor(3, uintptr(u.cfg.macIndex), 0x0409)
	if err != nil {
		return err
	}
	u.local, err = parseMAC(d)
	if err != nil {
		return err
	}
	ok, _, err = getAssociated.Call(u.control, 0, uintptr(unsafe.Pointer(&u.data)))
	if ok == 0 {
		return fmt.Errorf("ECM 数据接口未与控制接口组合: %w", err)
	}
	ok, _, err = setAlt.Call(u.data, 1)
	if ok == 0 {
		return fmt.Errorf("ECM alt 1: %w", err)
	}
	// SET_ETHERNET_PACKET_FILTER, directed and broadcast. WinUSB takes the
	// eight-byte SETUP packet by value on x64 and ARM64.
	const filter = 0x00000000000c4321
	var transferred uint32
	ok, _, err = controlTransfer.Call(u.control, filter, 0, 0, uintptr(unsafe.Pointer(&transferred)), 0)
	if ok == 0 {
		return fmt.Errorf("ECM packet filter: %w", err)
	}
	// Short packets delimit ECM frames. WinUSB must append a zero-length
	// packet when the frame size is an exact multiple of wMaxPacketSize.
	const shortPacketTerminate, pipeTransferTimeout = 1, 3
	var terminate byte = 1
	ok, _, err = setPipePolicy.Call(u.data, uintptr(u.cfg.out), shortPacketTerminate, 1, uintptr(unsafe.Pointer(&terminate)))
	if ok == 0 {
		return fmt.Errorf("ECM ZLP: %w", err)
	}
	for _, pipe := range []byte{u.cfg.in, u.cfg.out} {
		var timeout uint32 = 500
		ok, _, err = setPipePolicy.Call(u.data, uintptr(pipe), pipeTransferTimeout, 4, uintptr(unsafe.Pointer(&timeout)))
		if ok == 0 {
			return fmt.Errorf("ECM pipe %x timeout: %w", pipe, err)
		}
	}
	return nil
}

func (u *usbLink) read(buf []byte) ([]byte, error) {
	var n uint32
	ok, _, err := readPipe.Call(u.data, uintptr(u.cfg.in), uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)), uintptr(unsafe.Pointer(&n)), 0)
	if ok == 0 {
		if errors.Is(err, windows.ERROR_SEM_TIMEOUT) || errors.Is(err, windows.ERROR_TIMEOUT) {
			return nil, nil
		}
		return nil, fmt.Errorf("ECM read: %w", err)
	}
	return buf[:n], nil
}

func (u *usbLink) write(frame []byte) error {
	u.writes.Lock()
	defer u.writes.Unlock()
	var n uint32
	ok, _, err := writePipe.Call(u.data, uintptr(u.cfg.out), uintptr(unsafe.Pointer(&frame[0])),
		uintptr(len(frame)), uintptr(unsafe.Pointer(&n)), 0)
	if ok == 0 {
		return fmt.Errorf("ECM write: %w", err)
	}
	if int(n) != len(frame) {
		return io.ErrShortWrite
	}
	return nil
}

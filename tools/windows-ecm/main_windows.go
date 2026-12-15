// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wintun"
)

func configure(ctx context.Context, adapter *wintun.Adapter) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	luid := adapter.LUID()
	var index uint32
	convert := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("ConvertInterfaceLuidToIndex")
	code, _, _ := convert.Call(uintptr(unsafe.Pointer(&luid)), uintptr(unsafe.Pointer(&index)))
	if code != 0 {
		return windows.Errno(code)
	}
	id := strconv.FormatUint(uint64(index), 10)
	for _, args := range [][]string{
		{"interface", "ipv4", "set", "subinterface", id, "mtu=1500", "store=active"},
		{"interface", "ipv4", "set", "address", "name=" + id, "source=static", "address=" + hostIP,
			"mask=255.255.255.252", "gateway=none", "store=active"},
	} {
		cmd := exec.CommandContext(ctx, filepath.Join(dir, "netsh.exe"), args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("设置 USB 网卡 %s 失败: %w (%s)", id, err, out)
		}
	}
	return nil
}

func (u *usbLink) resolve(ctx context.Context) (mac, error) {
	buf := make([]byte, 2048)
	var next time.Time
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if ctx.Err() != nil {
			return mac{}, ctx.Err()
		}
		if time.Now().After(next) {
			if err := u.write(arpFrame(u.local, mac{})); err != nil {
				return mac{}, err
			}
			next = time.Now().Add(time.Second)
		}
		frame, err := u.read(buf)
		if err != nil {
			return mac{}, err
		}
		peer, request := arpSender(frame, u.local)
		if request {
			return peer, u.write(arpFrame(u.local, peer))
		}
		if peer.valid() {
			return peer, nil
		}
	}
	return mac{}, errors.New("USB 接口已打开，10 秒内未收到 192.168.78.1 的 ARP 应答")
}

func (u *usbLink) fromSpeaker(ctx context.Context, peer mac, session wintun.Session) error {
	buf := make([]byte, 2048)
	for ctx.Err() == nil {
		frame, err := u.read(buf)
		if err != nil {
			return err
		}
		if sender, request := arpSender(frame, u.local); request && sender == peer {
			if err := u.write(arpFrame(u.local, peer)); err != nil {
				return err
			}
			continue
		}
		packet := decapsulate(frame, u.local, peer)
		if packet == nil {
			continue
		}
		out, err := session.AllocateSendPacket(len(packet))
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return err
		}
		copy(out, packet)
		session.SendPacket(out)
	}
	return nil
}

func (u *usbLink) toSpeaker(ctx context.Context, peer mac, session wintun.Session) error {
	event := session.ReadWaitEvent()
	for ctx.Err() == nil {
		packet, err := session.ReceivePacket()
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			if _, err := windows.WaitForSingleObject(event, 250); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		frame := encapsulate(packet, u.local, peer)
		session.ReleaseReceivePacket(packet)
		if frame != nil {
			if err := u.write(frame); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkWeb(ctx context.Context) {
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(hostIP)}, Timeout: time.Second}
	for range 6 {
		conn, err := dialer.DialContext(ctx, "tcp4", deviceIP+":80")
		if err == nil {
			conn.Close()
			fmt.Printf("音箱管理端口已连接，请打开 http://%s/\n", deviceIP)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
	fmt.Println("音箱已回应 ARP，管理端口 80 暂未连通。驱动将继续运行。")
}

func run(ctx context.Context) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("请右键 Start.cmd，选择「以管理员身份运行」")
	}
	path, err := prepareDevice()
	if err != nil {
		return err
	}
	link, err := openUSB(path)
	if err != nil {
		return err
	}
	defer link.close()
	fmt.Printf("ECM 已打开，USB 主机 MAC %X，接收端点 %02X，发送端点 %02X\n", link.local, link.cfg.in, link.cfg.out)
	peer, err := link.resolve(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("音箱 %s 已回应 ARP，MAC %X\n", deviceIP, peer)
	adapter, err := wintun.CreateAdapter("CMCC Speaker ECM", "Wintun", nil)
	if err != nil {
		return fmt.Errorf("创建 Wintun 网卡失败: %w", err)
	}
	defer adapter.Close()
	session, err := adapter.StartSession(0x400000)
	if err != nil {
		return err
	}
	defer session.End()
	if err := configure(ctx, adapter); err != nil {
		return err
	}
	fmt.Printf("USB 网卡地址 %s/30。使用时保持窗口打开，按 Ctrl+C 结束。\n", hostIP)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- link.toSpeaker(ctx, peer, session) }()
	go func() { done <- link.fromSpeaker(ctx, peer, session) }()
	go checkWeb(ctx)
	first := <-done
	cancel()
	return errors.Join(first, <-done)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

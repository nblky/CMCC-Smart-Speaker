// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"net"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// A local client choosing a socket name must not acquire a protocol label.
// Check the kernel-supplied process ID on each datagram, including after a restart.
func enableSatelliteCredentials(conn *net.UnixConn) ([]byte, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		optionErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_PASSCRED, 1)
	}); err != nil {
		return nil, err
	}
	return make([]byte, syscall.CmsgSpace(syscall.SizeofUcred)), optionErr
}

func volumeSender(control []byte, flags int) (int, bool) {
	msgs, err := syscall.ParseSocketControlMessage(control)
	valid := err == nil && flags&(syscall.MSG_TRUNC|syscall.MSG_CTRUNC) == 0 && len(msgs) == 1
	pid := 0
	for _, msg := range msgs {
		if fds, err := syscall.ParseUnixRights(&msg); err == nil {
			for _, fd := range fds {
				_ = syscall.Close(fd)
			}
			valid = false
		} else if cred, err := syscall.ParseUnixCredentials(&msg); err == nil {
			pid = int(cred.Pid)
		} else {
			valid = false
		}
	}
	return pid, valid
}

func isSatelliteProcess(pid int) bool {
	if pid <= 1 || read("/run/cmcc-ha/voice.pid") != strconv.Itoa(pid) {
		return false
	}
	program, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	return err == nil && program == "/usr/bin/linux-voice-assistant-cpp"
}

func s1MonotonicMillis() uint64 {
	var value unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &value) != nil {
		return 0
	}
	return uint64(value.Sec)*1000 + uint64(value.Nsec)/1000000
}

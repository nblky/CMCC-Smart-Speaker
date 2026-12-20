// SPDX-License-Identifier: GPL-2.0-only
//go:build !linux

package main

import (
	"errors"
	"net"
)

func enableSatelliteCredentials(*net.UnixConn) ([]byte, error) {
	return nil, errors.New("S1 satellite credentials require Linux")
}
func volumeSender([]byte, int) (int, bool) { return 0, false }
func isSatelliteProcess(int) bool          { return false }

func s1MonotonicMillis() uint64 { return 0 }

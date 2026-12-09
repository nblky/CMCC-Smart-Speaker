// SPDX-License-Identifier: GPL-2.0-only
package main

import "testing"

func TestVolumeEchoTolerance(t *testing.T) {
	if absDiff(64, 68) != 4 || absDiff(68, 64) != 4 || absDiff(64, 64) != 0 {
		t.Fatal("unexpected AVRCP echo distance")
	}
}

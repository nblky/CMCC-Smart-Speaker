// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"strings"
	"testing"

	"cmcc-speaker/webui/internal/fwupgrade"
)

func TestPartitionCapacity(t *testing.T) {
	// The shipped migration image uses 35 of 120 eraseblocks. A bad block
	// at physical index 378 is block 90 relative to the start of boot.
	const shipped = 4556800
	for _, tc := range []struct {
		name, count    string
		size, required int
		wantErr        string
	}{
		{"boot", "0", fwupgrade.BootLimit, shipped, ""},
		{"boot", "1", fwupgrade.BootLimit, shipped, ""},
		{"boot", "85", fwupgrade.BootLimit, shipped, ""},
		{"boot", "86", fwupgrade.BootLimit, shipped, "4456448 usable bytes"},
		{"boot", "1", fwupgrade.BootLimit, fwupgrade.BootLimit - eraseBlock, ""},
		{"boot", "1", fwupgrade.BootLimit, fwupgrade.BootLimit - eraseBlock + page, "boot NAND bad_blocks=1"},
		{"boot", "-1", fwupgrade.BootLimit, shipped, "invalid bad_blocks"},
		{"boot", "", fwupgrade.BootLimit, shipped, "invalid bad_blocks"},
		{"boot", "121", fwupgrade.BootLimit, shipped, "invalid bad_blocks"},
		{"boot", "4294967296", fwupgrade.BootLimit, shipped, "invalid bad_blocks"},
		{"recovery", "0", capacity, capacity, ""},
		{"recovery", "1", capacity, capacity, "recovery NAND bad_blocks=1"},
		{"misc", "1", 2 << 20, 2 << 20, "misc NAND bad_blocks=1"},
	} {
		err := checkCapacity(tc.name, tc.count, tc.size, tc.required)
		if (err != nil) != (tc.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s count=%q required=%d: got %v, want %q", tc.name, tc.count, tc.required, err, tc.wantErr)
		}
	}
}

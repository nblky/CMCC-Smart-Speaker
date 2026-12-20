// SPDX-License-Identifier: GPL-2.0-only
// Compiled only by the host reference check, as a Go test overlay in app/webui.
package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestExportS1VolumeReference(t *testing.T) {
	var out strings.Builder
	out.WriteString("percent,step,down,up,mixer\n")
	for p := 0; p <= 100; p++ {
		fmt.Fprintf(&out, "%d,%d,%d,%d,%d\n", p, cmccVolumeStep(p),
			cmccKeyVolume(p, -1), cmccKeyVolume(p, 1), cmccVolumeMixer(p))
	}
	if err := os.WriteFile(os.Getenv("S1_VOLUME_REFERENCE"), []byte(out.String()), 0600); err != nil {
		t.Fatal(err)
	}
}

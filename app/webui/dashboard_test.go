// SPDX-License-Identifier: GPL-2.0-only

package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestDashboardAssets(t *testing.T) {
	old := model
	t.Cleanup(func() { model = old })
	refs := regexp.MustCompile(`(?:src|href)="(/[^"#]+\.(?:js|css))"`)
	for _, model = range []string{"CMCC-S1", "CMCC-SL1", miniModel} {
		w := httptest.NewRecorder()
		serveDashboard(w, httptest.NewRequest("GET", "/", nil))
		html := w.Body.String()
		if !strings.Contains(html, "<title>"+model+"</title>") || !strings.Contains(html, `id="report-export"`) {
			t.Fatal(model)
		}
		for _, pair := range refs.FindAllStringSubmatch(html, -1) {
			out := httptest.NewRecorder()
			if !serveDashboard(out, httptest.NewRequest("GET", pair[1], nil)) || out.Code != 200 || out.Body.Len() == 0 {
				t.Fatal(pair[1])
			}
		}
	}
}

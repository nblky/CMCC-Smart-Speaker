// SPDX-License-Identifier: GPL-2.0-only
package service

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func rig(t *testing.T) (Slots, func(uint64) []byte) {
	t.Helper()
	root, key, _, gateway := fixtures(t)
	slots := Slots{Store: t.TempDir(), RAM: t.TempDir(), Key: key.Public().(ed25519.PublicKey), Gateway: gateway, Switch: func(string) error { return nil }}
	return slots, func(seq uint64) []byte {
		b, err := Pack(key, gateway, "test", seq, filepath.Join(root, layout[0].name), filepath.Join(root, "ui"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}
func install(t *testing.T, d Slots, pkg []byte, active string) string {
	t.Helper()
	n, err := d.Install(bytes.NewReader(pkg), Digest(pkg), active)
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.read()
	if err != nil || n != s.Current.Sequence || s.High != n {
		t.Fatal(s, err)
	}
	return s.Current.Slot
}
func TestInterruptedTrialsNeverBoot(t *testing.T) {
	d, pkg := rig(t)
	active := ""
	for seq := uint64(1); seq <= 5; seq++ {
		active = install(t, d, pkg(seq), active)
	}
	before, _ := d.read()
	// Interrupt a third slot write, then reset RAM as on power loss.
	if err := os.WriteFile(filepath.Join(d.Store, "c.pkg"), pkg(6)[:300], 0600); err != nil {
		t.Fatal(err)
	}
	d.RAM = t.TempDir()
	if picked, err := d.Restore(); err != nil || picked != active {
		t.Fatal(picked, err)
	}
	for _, test := range []struct {
		data       []byte
		id, active string
	}{
		{pkg(5), Digest(pkg(5)), active}, {pkg(6), Digest(pkg(6)), ""}, {pkg(6), Digest(pkg(5)), active},
		{pkg(6)[:300], Digest(pkg(6)), active}, {pkg(6), "wrong", active},
	} {
		d.Switch = func(string) error { t.Fatal("unverified switch"); return nil }
		if _, err := d.Install(bytes.NewReader(test.data), test.id, test.active); err == nil {
			t.Fatal("invalid update")
		}
		if got, err := d.read(); got != before || err != nil {
			t.Fatal(got, err)
		}
	}
	var attempts []string
	d.Switch = func(slot string) error {
		attempts = append(attempts, slot)
		if slot != active {
			return errors.New("trial process died")
		}
		return nil
	}
	if _, err := d.Install(bytes.NewReader(pkg(6)), Digest(pkg(6)), active); err == nil {
		t.Fatal("failed process committed")
	}
	if !reflect.DeepEqual(attempts, []string{"c", active}) {
		t.Fatal(attempts)
	}
	if got, err := d.read(); got != before || err != nil {
		t.Fatal(got, err)
	}
}
func TestRecoveryPreservesSequence(t *testing.T) {
	for _, mode := range []string{"bad-current", "failed-start", "bad-both", "changed-gateway", "linked-current"} {
		t.Run(mode, func(t *testing.T) {
			d, pkg := rig(t)
			old := install(t, d, pkg(10), "")
			current := install(t, d, pkg(12), old)
			d.RAM = t.TempDir()
			want := old
			damage := func(slot string) {
				if err := os.WriteFile(filepath.Join(d.Store, slot+".pkg"), []byte("short"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "bad-current":
				damage(current)
			case "bad-both":
				damage(current)
				damage(old)
				want = ""
			case "changed-gateway":
				d.Gateway = Digest([]byte("new gateway"))
				want = ""
			case "linked-current":
				path := filepath.Join(d.Store, current+".pkg")
				if os.Rename(path, path+".save") != nil || os.Symlink(path+".save", path) != nil {
					t.Fatal("link fixture")
				}
			case "failed-start":
				d.Switch = func(s string) error {
					if s == current {
						return errors.New("bad health")
					}
					return nil
				}
			}
			if slot, err := d.Restore(); err == nil || slot != want {
				t.Fatal(slot, err)
			}
			state, err := d.read()
			if err != nil || state.High != 12 || state.Current.Slot != want || state.Prior.Slot != "" {
				t.Fatal(state, err)
			}
			if _, err := d.Install(bytes.NewReader(pkg(11)), Digest(pkg(11)), want); err == nil {
				t.Fatal("accepted downgrade")
			}
			d.RAM = t.TempDir()
			if slot, err := d.Restore(); err != nil || slot != want {
				t.Fatal(slot, err)
			}
		})
	}
}
func TestCorruptSelectionFailsClosed(t *testing.T) {
	d, pkg := rig(t)
	install(t, d, pkg(4), "")
	file := filepath.Join(d.Store, "state.json")
	good, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	d.Switch = func(string) error { t.Fatal("unexpected activation"); return nil }
	for _, raw := range [][]byte{nil, []byte("{}"), good[:20], append(good, ' '), bytes.Replace(good, []byte(`"a"`), []byte(`"../other"`), 1)} {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if raw != nil {
			if err := os.WriteFile(file, raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := d.Restore(); err == nil {
			t.Fatal("bad metadata")
		}
		if _, err := d.Install(bytes.NewReader(pkg(5)), Digest(pkg(5)), ""); err == nil {
			t.Fatal("lost sequence floor")
		}
	}
}

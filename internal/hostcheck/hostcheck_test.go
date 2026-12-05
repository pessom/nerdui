// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package hostcheck

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func host(t *testing.T, files map[string]string) Paths {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Paths{Proc: filepath.Join(root, "proc"), Sys: filepath.Join(root, "sys")}
}

func TestAppArmorSignals(t *testing.T) {
	ubuntu := map[string]string{
		"sys/module/apparmor/parameters/enabled":                    "Y",
		"proc/sys/kernel/apparmor_restrict_unprivileged_unconfined": "1",
		"proc/sys/kernel/osrelease":                                 "7.0.0-1017-gcp",
	}
	with := func(name, value string) map[string]string {
		m := maps.Clone(ubuntu)
		if value == "" {
			delete(m, name)
		} else {
			m[name] = value
		}
		return m
	}
	tests := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"Ubuntu 26.04", ubuntu, true},
		{"restriction off", with("proc/sys/kernel/apparmor_restrict_unprivileged_unconfined", "0"), false},
		{"no restriction setting", with("proc/sys/kernel/apparmor_restrict_unprivileged_unconfined", ""), false},
		{"AppArmor disabled", with("sys/module/apparmor/parameters/enabled", "N"), false},
		{"no AppArmor", with("sys/module/apparmor/parameters/enabled", ""), false},
		{"Linux 6", with("proc/sys/kernel/osrelease", "6.17.0-14-generic"), false},
		{"Linux 8", with("proc/sys/kernel/osrelease", "8.1.0"), true},
		{"nothing readable", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slices.Contains(Check(host(t, tt.files), Nerdctl{}), AppArmorSignals)
			if got != tt.want {
				t.Errorf("AppArmorSignals = %v, want %v", got, tt.want)
			}
		})
	}
}

// nerdctl 2.4.3 fixes its profile, but one loaded before the upgrade stays in the kernel.
func TestAppArmorSignalsFixedProfile(t *testing.T) {
	ubuntu := map[string]string{
		"sys/module/apparmor/parameters/enabled":                    "Y",
		"proc/sys/kernel/apparmor_restrict_unprivileged_unconfined": "1",
		"proc/sys/kernel/osrelease":                                 "7.0.0-1017-gcp",
	}
	now := time.Now()
	tests := []struct {
		name    string
		version string
		loaded  time.Duration // profile load time relative to the nerdctl install; 0: not loaded
		want    bool
	}{
		{"nerdctl 2.4.2", "2.4.2", 0, true},
		{"nerdctl 2.3.5", "2.3.5", 0, true},
		{"nerdctl 2.4.3, profile not loaded", "2.4.3", 0, false},
		{"nerdctl 2.4.3, profile loaded after the install", "2.4.3", time.Hour, false},
		{"nerdctl 2.4.3, profile loaded before the install", "v2.4.3", -time.Hour, true},
		{"nerdctl 2.5.0", "2.5.0", time.Hour, false},
		{"unknown version", "", time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := host(t, ubuntu)
			bin := filepath.Join(t.TempDir(), "nerdctl")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // test binary
				t.Fatal(err)
			}
			// Installed now: both mtime and ctime (the write above).
			if err := os.Chtimes(bin, now, now); err != nil {
				t.Fatal(err)
			}
			if tt.loaded != 0 {
				dir := filepath.Join(p.Sys, "kernel/security/apparmor/policy/profiles", profileName+".201")
				if err := os.MkdirAll(dir, 0o750); err != nil {
					t.Fatal(err)
				}
				at := now.Add(tt.loaded)
				if err := os.Chtimes(dir, at, at); err != nil {
					t.Fatal(err)
				}
			}
			got := slices.Contains(Check(p, Nerdctl{Path: bin, Version: tt.version}), AppArmorSignals)
			if got != tt.want {
				t.Errorf("AppArmorSignals = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNerdctlFixed(t *testing.T) {
	for v, want := range map[string]bool{
		"2.4.3": true, "v2.4.10": true, "2.5.0": true, "3.0.0": true, "2.4.3-rc.1": true,
		"2.4.2": false, "2.3.9": false, "1.7.36": false, "": false, "2.4": false,
	} {
		if got := nerdctlFixed(v); got != want {
			t.Errorf("nerdctlFixed(%q) = %v, want %v", v, got, want)
		}
	}
}

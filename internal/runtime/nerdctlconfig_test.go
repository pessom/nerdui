// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pessom/nerdui/internal/hostroot"
)

// In a container, nerdctl.toml and the CNI plugin directory are the host's (#145).
func TestLoadNerdctlConfigFromHostRoot(t *testing.T) {
	root := t.TempDir()
	hostroot.Set(root)
	t.Cleanup(func() { hostroot.Set("") })
	t.Setenv("NERDCTL_TOML", "") // restored after the test
	if err := os.Unsetenv("NERDCTL_TOML"); err != nil {
		t.Fatal(err)
	}
	tomlPath, file := NerdctlTOML()
	if file != filepath.Join(root, tomlPath) {
		t.Fatalf("NerdctlTOML = %q %q", tomlPath, file)
	}
	mkdir := func(p string) {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// No file: nerdctl's defaults, with the host's plugin directory (nerdctl-full).
	mkdir("/usr/local/libexec/cni")
	mkdir("/usr/lib/cni")
	cfg, path, err := LoadNerdctlConfig()
	if err != nil || path != tomlPath || cfg.CNIPath != "/usr/local/libexec/cni" {
		t.Fatalf("defaults: %q %q %v", cfg.CNIPath, path, err)
	}

	// The host's file wins over the detected directory.
	mkdir(filepath.Dir(tomlPath))
	toml := "data_root = \"/srv/nerdctl\"\ncni_path = \"/srv/cni\"\n"
	if err := os.WriteFile(file, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, _, err = LoadNerdctlConfig(); err != nil || cfg.DataRoot != "/srv/nerdctl" || cfg.CNIPath != "/srv/cni" {
		t.Fatalf("host file: %q %q %v", cfg.DataRoot, cfg.CNIPath, err)
	}
	if err := os.WriteFile(file, []byte("data_root = \"/srv/nerdctl\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, _, _ = LoadNerdctlConfig(); cfg.CNIPath != "/usr/local/libexec/cni" {
		t.Fatalf("no cni_path in the file: %q", cfg.CNIPath)
	}

	// Without any candidate, nerdctl's default.
	if err := os.RemoveAll(filepath.Join(root, "usr")); err != nil {
		t.Fatal(err)
	}
	if got := hostCNIPath(); got != "/opt/cni/bin" {
		t.Fatalf("hostCNIPath = %q", got)
	}
}

// $NERDCTL_TOML is a path nerdui sees as it is: in a container it already leads to the host.
func TestNerdctlTOMLFromEnv(t *testing.T) {
	hostroot.Set(t.TempDir())
	t.Cleanup(func() { hostroot.Set("") })
	t.Setenv("NERDCTL_TOML", "/proc/1/root/etc/nerdctl/nerdctl.toml")
	if path, file := NerdctlTOML(); path != file || file != "/proc/1/root/etc/nerdctl/nerdctl.toml" {
		t.Fatalf("NerdctlTOML = %q %q", path, file)
	}
}

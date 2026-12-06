// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/containerd/errdefs"
	"golang.org/x/sys/unix"
)

// A container's tree as /proc/<pid>/root shows it: paths resolve inside it, also through
// absolute symlinks, and never reach the host (#21, ADR-0064).
func TestContainerFilesInRoot(t *testing.T) {
	// nerdui's service runs with a strict umask; new files still get 0644.
	defer unix.Umask(unix.Umask(0o077))
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "secret")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(outside, []byte("host secret"), 0o600))
	for _, d := range []string{"usr/bin", "etc", "tmp"} {
		must(os.MkdirAll(filepath.Join(root, d), 0o750))
	}
	must(os.WriteFile(filepath.Join(root, "usr/bin/tool"), []byte("#!/bin/sh\n"), 0o600))
	must(os.WriteFile(filepath.Join(root, "etc/app.conf"), []byte("a=1\n"), 0o600))
	must(os.Symlink("/usr/bin", filepath.Join(root, "bin")))                 // absolute, inside
	must(os.Symlink("/../../secret", filepath.Join(root, "etc/escape")))     // tries the host
	must(os.Symlink(outside, filepath.Join(root, "etc/host")))               // a host path
	must(os.Symlink("app.conf", filepath.Join(root, "etc/link.conf")))       // relative
	must(os.Symlink("/etc/app.conf", filepath.Join(root, "tmp/target.txt"))) // upload must not follow

	entries, _, err := listIn(root, "/")
	must(err)
	var bin VolumeEntry
	for _, e := range entries {
		if e.Name == "bin" {
			bin = e
		}
	}
	if bin.Type != "symlink" || bin.Target != "/usr/bin" || bin.TargetType != "dir" {
		t.Fatalf("bin = %+v", bin)
	}
	// Through the absolute symlink, as the container sees it.
	if list, _, err := listIn(root, "/bin"); err != nil || len(list) != 1 || list[0].Name != "tool" {
		t.Fatalf("/bin = %+v, %v", list, err)
	}
	if f, err := previewIn(root, "/etc/link.conf"); err != nil || f.Content != "a=1\n" {
		t.Fatalf("relative link = %+v, %v", f, err)
	}
	// Escapes resolve inside the root, where nothing is.
	for _, p := range []string{"/etc/escape", "/etc/host", "/../secret", "/../../secret"} {
		if _, err := previewIn(root, p); !errors.Is(err, errdefs.ErrNotFound) {
			t.Errorf("%s: %v", p, err)
		}
	}

	// Upload: a new file, a replaced one; never through a symlink or out of the root.
	if n, err := uploadIn(root, "/etc", "new.txt", strings.NewReader("hello")); err != nil || n != 5 {
		t.Fatalf("upload = %d, %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "etc/new.txt")); string(b) != "hello" {
		t.Fatalf("uploaded %q", b)
	}
	if fi, _ := os.Stat(filepath.Join(root, "etc/new.txt")); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode of a new file = %v", fi.Mode())
	}
	if _, err := uploadIn(root, "/tmp", "target.txt", strings.NewReader("x")); err == nil {
		t.Error("upload followed a symlink")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "etc/app.conf")); string(b) != "a=1\n" {
		t.Errorf("app.conf changed to %q", b)
	}
	if _, err := uploadIn(root, "/bin", "x", strings.NewReader("x")); err != nil {
		t.Errorf("upload through an absolute directory link: %v", err)
	}
	for _, name := range []string{"../x", "a/b", "..", ""} {
		if _, err := uploadIn(root, "/etc", name, strings.NewReader("x")); !errors.Is(err, errdefs.ErrInvalidArgument) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(outside); string(b) != "host secret" {
		t.Fatal("the host file changed")
	}

	// A directory downloads as an archive of links, not of their targets.
	d, err := downloadIn(root, "/etc")
	must(err)
	var buf bytes.Buffer
	must(d.Write(&buf))
	_ = d.Close()
	gz, err := gzip.NewReader(&buf)
	must(err)
	tr := tar.NewReader(gz)
	names := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		must(err)
		names[h.Name] = h.Linkname
	}
	if _, ok := names["etc/app.conf"]; !ok || names["etc/escape"] != "/../../secret" || d.Name != "etc.tar.gz" {
		t.Fatalf("archive %s: %v", d.Name, names)
	}
}

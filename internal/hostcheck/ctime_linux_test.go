// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package hostcheck

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An archive keeps the build time as mtime; the extraction (ctime) is when it was installed.
func TestInstalledAtUsesChangeTime(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "nerdctl")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // test binary
		t.Fatal(err)
	}
	built := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(bin, built, built); err != nil {
		t.Fatal(err)
	}
	got, ok := installedAt(bin)
	if !ok || time.Since(got) > time.Minute {
		t.Errorf("installedAt = %v, %v; want about now", got, ok)
	}
}

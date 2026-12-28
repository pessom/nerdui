// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !unix

package hostroot

import (
	"errors"
	"os/exec"
)

// Apply does nothing: a host root needs chroot.
func Apply(*exec.Cmd) {}

// Exec is not supported without chroot.
func Exec(string, []string) error { return errors.New("not supported on this platform") }

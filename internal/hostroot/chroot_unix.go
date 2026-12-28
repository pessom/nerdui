// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package hostroot

import (
	"os"
	"os/exec"
	"syscall"
)

// Apply makes cmd run chrooted into the host root, if any. Its Path and Dir are host paths.
func Apply(cmd *exec.Cmd) {
	r := Dir()
	if r == "" {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Chroot = r
}

// Exec replaces the process with the host program name, chrooted into the host root. It is
// the systemd-run of the image (#145): nerdctl creates healthcheck timers with it.
func Exec(name string, args []string) error {
	r := Dir()
	if r == "" {
		return syscall.ENOENT
	}
	p, err := LookPath(name)
	if err != nil {
		return err
	}
	if err := syscall.Chroot(r); err != nil {
		return err
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	return syscall.Exec(p, append([]string{name}, args...), os.Environ()) //nolint:gosec // G204: a fixed host program
}

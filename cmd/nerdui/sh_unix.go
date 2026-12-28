// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// runShell replaces the process with the plain command of `sh -c <command>`.
func runShell(args []string) error {
	words, err := shellWords(args)
	if err != nil {
		return err
	}
	p, err := exec.LookPath(words[0])
	if err != nil {
		return err
	}
	return syscall.Exec(p, words, os.Environ()) //nolint:gosec // G204: the command nerdctl was given, as sh would run it
}

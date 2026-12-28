// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

// Package hostshell runs a shell on the host nerdui runs on, in a pseudo terminal (#67,
// ADR-0065). nerdui runs as root on the host (ADR-0003): the shell is a root shell.
package hostshell

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"

	"github.com/containerd/console"

	"github.com/pessom/nerdui/internal/hostroot"
)

// TermSize is a terminal's size in characters.
type TermSize struct{ Cols, Rows uint16 }

// Command is the shell of the host: bash as a login shell where it exists, otherwise sh.
func Command() []string {
	for _, sh := range []string{"/bin/bash", "/usr/bin/bash"} {
		if _, err := hostroot.Stat(sh); err == nil {
			return []string{sh, "-l"}
		}
	}
	return []string{"/bin/sh", "-l"}
}

// Run starts the shell with a terminal of size, copies stdin to it and its output to out,
// applies resizes, and returns its exit code. Ending ctx kills the shell and everything it
// started in its session.
func Run(ctx context.Context, size TermSize, stdin io.Reader, out io.Writer, resize <-chan TermSize) (int, error) {
	pty, tty, err := console.NewPty()
	if err != nil {
		return -1, err
	}
	defer pty.Close() //nolint:errcheck // closed with the session
	if size.Cols > 0 && size.Rows > 0 {
		_ = pty.Resize(console.WinSize{Width: size.Cols, Height: size.Rows})
	}
	slave, err := os.OpenFile(tty, os.O_RDWR|syscall.O_NOCTTY, 0) //nolint:gosec // G304: the pty's own slave
	if err != nil {
		return -1, err
	}
	argv := Command()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // G204: a fixed shell
	// Ending ctx kills the whole session: the shell and what it started.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	name, home := account()
	cmd.Dir = home
	cmd.Env = []string{
		"TERM=xterm-256color", "HOME=" + home, "USER=" + name, "LOGNAME=" + name, "SHELL=" + argv[0],
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	}
	// A new session with the terminal as its controlling terminal, so the shell has job
	// control and ^C reaches its foreground programs.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	hostroot.Apply(cmd) // in a container, the host's shell and files (#145)
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		return -1, err
	}
	_ = slave.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s, ok := <-resize:
				if !ok {
					return
				}
				_ = pty.Resize(console.WinSize{Width: s.Cols, Height: s.Rows})
			case <-done:
				return
			}
		}
	}()
	go func() { _, _ = io.Copy(pty, stdin) }()
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(out, pty) // ends with an error once the shell's side is closed
		close(copied)
	}()

	err = cmd.Wait()
	_ = pty.Close()
	<-copied
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	}
	return -1, err
}

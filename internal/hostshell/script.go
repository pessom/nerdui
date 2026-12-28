// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package hostshell

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"os/user"
	"syscall"
	"time"

	"github.com/pessom/nerdui/internal/hostroot"
)

// account is the name and home of nerdui's user (root in production); the home is "/" when
// the host has no such directory.
func account() (name, home string) {
	name, home = "root", "/"
	if u, err := user.Current(); err == nil {
		name = u.Username
		if fi, err := hostroot.Stat(u.HomeDir); err == nil && fi.IsDir() {
			home = u.HomeDir
		}
	}
	return name, home
}

// RunScript runs script with /bin/sh -c on the host (#105, ADR-0071), as nerdui's user (root
// in production), in its home with a minimal environment, and writes its output to out. It
// returns the script's exit code. Ending ctx kills the script and everything it started.
func RunScript(ctx context.Context, script string, out io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script) //nolint:gosec // G204: running the script is the point; callers check host:exec and the host's switch
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Stdout, cmd.Stderr = out, out
	// A process that left the group (a daemon) must not keep the run open through the output.
	cmd.WaitDelay = 5 * time.Second
	hostroot.Apply(cmd) // in a container, the host's shell and files (#145)
	name, home := account()
	cmd.Dir = home
	cmd.Env = []string{
		"HOME=" + home, "USER=" + name, "LOGNAME=" + name, "SHELL=/bin/sh",
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case ctx.Err() != nil:
		return -1, ctx.Err()
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	}
	return -1, err
}

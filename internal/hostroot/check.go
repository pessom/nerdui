// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package hostroot

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Mount is a host path nerdui needs at the same path inside its container: the paths it
// passes to containerd, nerdctl and the host are host paths.
type Mount struct {
	Path string
	// Why is shown when the mount is missing.
	Why string
	// Required mounts stop the start; the others are reported when the host has the path.
	Required bool
}

// Problem is a mount that is missing or comes from elsewhere.
type Problem struct {
	Mount  Mount
	Reason string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s (%s): %s", p.Mount.Path, p.Mount.Why, p.Reason)
}

// Check verifies, when nerdui runs in a container, that the host root is the host's and that
// each mount is the host's path bind-mounted at the same path. Bind mounts keep the device
// and inode of their source, so a path is the host's when both views are the same file.
func Check(mounts []Mount) ([]Problem, error) {
	r := Dir()
	if r == "" {
		return nil, nil
	}
	self, err := os.Stat("/")
	if err != nil {
		return nil, err
	}
	host, err := os.Stat(r)
	if err != nil {
		return nil, fmt.Errorf("host root %s: %w", r, err)
	}
	if os.SameFile(self, host) {
		return nil, ErrNotHost
	}
	var out []Problem
	for _, m := range mounts {
		if m.Path == "" {
			continue
		}
		hostFI, err := Stat(m.Path)
		if err != nil {
			if m.Required {
				out = append(out, Problem{m, "missing on the host"})
			}
			continue
		}
		fi, err := os.Stat(m.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			out = append(out, Problem{m, "not mounted into the container"})
		case err != nil:
			out = append(out, Problem{m, err.Error()})
		case !os.SameFile(fi, hostFI):
			out = append(out, Problem{m, "not the host's " + m.Path + ": mount it at the same path as on the host"})
		}
	}
	return out, nil
}

// Required returns an error listing the problems of required mounts; nil when there are none.
func Required(problems []Problem) error {
	var lines []string
	for _, p := range problems {
		if p.Mount.Required {
			lines = append(lines, p.String())
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf("nerdui runs in a container (--host-root) without the host paths it needs, "+
		"see docs/deployment.md \"Container\":\n  %s", strings.Join(lines, "\n  "))
}

// Link makes the host path p available at p in the container as a link into the host root,
// when the container does not have p and the host does. It suits paths that are read, run or
// connected to (plugins, sockets), not paths that are mounted from: a mount does not cross
// into the host's mount namespace. It reports whether it made the link.
func Link(p string) (bool, error) {
	r := Dir()
	if r == "" || p == "" || !filepath.IsAbs(p) {
		return false, nil
	}
	if _, err := os.Lstat(p); err == nil {
		return false, nil
	}
	target, err := Resolve(p)
	if err != nil {
		return false, nil //nolint:nilerr // the host does not have p
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // G301: the container's own directories
		return false, err
	}
	if err := os.Symlink(target, p); err != nil {
		return false, err
	}
	return true, nil
}

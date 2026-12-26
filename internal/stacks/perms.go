// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package stacks

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Files of the stacks nerdui keeps are bind-mounted into containers that often run as another
// user (Grafana as 472, for example), so they must be readable by others whatever the service's
// umask (the systemd unit sets 0077), as configs are (#387). The stacks and Git directories
// themselves stay 0700, so users of the host still cannot reach the files. .env files and
// their backups, which hold variables, stay private; Git's own data is left alone.

// private reports whether a stack file must stay readable by its owner only.
func private(name string) bool { return strings.HasPrefix(name, ".env") }

// ShareFiles makes the directories and files of a stack directory readable by containers:
// directories get group and others read and search, files group and others read, except .env
// files, which lose them. .git directories and symbolic links are skipped.
func ShareFiles(dir string) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // read-only use
	// Paths stay inside the root: a symbolic link swapped in meanwhile cannot lead elsewhere.
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode().Perm()
		want := mode
		switch {
		case d.IsDir():
			want |= 0o055
		case !info.Mode().IsRegular():
			return nil
		case private(d.Name()):
			want &^= 0o077
		default:
			want |= 0o044
		}
		if want == mode {
			return nil
		}
		return root.Chmod(p, want)
	})
}

// shareKept shares the files of a stack nerdui keeps (managed or Git); the files of other
// stacks are the administrator's and keep their permissions.
func shareKept(def Definition) error {
	if def.Mode != ModeManaged && def.Mode != ModeGit {
		return nil
	}
	return ShareFiles(def.Dir)
}

// ShareAll shares the files of every stack directory under dir (the stacks or Git directory),
// fixing those written before #387. dir itself is left as is.
func ShareAll(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if err := ShareFiles(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package configs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/containerd/errdefs"
)

// Dir is the directory of delivered configs on a host: <data-dir>/configs.
type Dir struct{ Path string }

// Delivered is a config on a host.
type Delivered struct {
	Name string `json:"name"`
	// Path is the config's directory on the host, for bind mounts.
	Path      string     `json:"path"`
	Files     []FileInfo `json:"files"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// Write puts the files of a config into its directory, replacing files in place so that
// containers mounting them see the new content, and removes files no longer in the config.
// Writes cannot leave the directory (os.Root): symlinks pointing out are refused.
func (d Dir) Write(name string, files []File) (Delivered, error) {
	if err := ValidName(name); err != nil {
		return Delivered{}, err
	}
	files, err := ValidFiles(files)
	if err != nil {
		return Delivered{}, err
	}
	dir := filepath.Join(d.Path, name)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: containers read the files
		return Delivered{}, err
	}
	// The data directory may be 0700: the configs directory itself is traversable.
	_ = os.Chmod(d.Path, 0o755) //nolint:gosec // G302: see above
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Delivered{}, err
	}
	defer root.Close() //nolint:errcheck // read-only handle
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.Path] = true
		if parent := path.Dir(f.Path); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return Delivered{}, fmt.Errorf("%s: %w", f.Path, err)
			}
		}
		if err := writeFile(root, f); err != nil {
			return Delivered{}, fmt.Errorf("%s: %w", f.Path, err)
		}
	}
	if err := prune(root, keep); err != nil {
		return Delivered{}, err
	}
	// nerdui's umask (0077 under systemd) leaves new directories closed: containers that run
	// as another user read the files through them.
	if err := openDirs(root); err != nil {
		return Delivered{}, err
	}
	return d.describe(name)
}

func writeFile(root *os.Root, f File) error {
	if fi, err := root.Lstat(f.Path); err == nil && !fi.Mode().IsRegular() {
		if fi.IsDir() {
			return fmt.Errorf("%w: a directory is in the way", errdefs.ErrConflict)
		}
		if err := root.Remove(f.Path); err != nil {
			return err
		}
	}
	w, err := root.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fs.FileMode(f.Mode))
	if err != nil {
		return err
	}
	if _, err := w.Write(f.Content); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return root.Chmod(f.Path, fs.FileMode(f.Mode))
}

// openDirs makes the config's directories traversable and readable (0755).
func openDirs(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return err
		}
		return root.Chmod(p, 0o755) //nolint:gosec // G302: containers read the files
	})
}

// prune removes files not in keep, then directories left empty.
func prune(root *os.Root, keep map[string]bool) error {
	var dirs []string
	err := fs.WalkDir(root.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return err
		}
		if e.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if !keep[p] {
			return root.Remove(p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Deepest first; a directory that still has files stays.
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, p := range dirs {
		_ = root.Remove(p)
	}
	return nil
}

// Remove deletes a delivered config.
func (d Dir) Remove(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	dir := filepath.Join(d.Path, name)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: config %q is not on this host", errdefs.ErrNotFound, name)
	}
	return os.RemoveAll(dir)
}

// List returns the configs delivered to this host.
func (d Dir) List() ([]Delivered, error) {
	entries, err := os.ReadDir(d.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return []Delivered{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Delivered{}
	for _, e := range entries {
		if !e.IsDir() || ValidName(e.Name()) != nil {
			continue
		}
		v, err := d.describe(e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (d Dir) describe(name string) (Delivered, error) {
	dir := filepath.Join(d.Path, name)
	v := Delivered{Name: name, Path: dir, Files: []FileInfo{}}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		v.Files = append(v.Files, FileInfo{Path: filepath.ToSlash(rel), Size: fi.Size(), Mode: uint32(fi.Mode().Perm())})
		if fi.ModTime().After(v.UpdatedAt) {
			v.UpdatedAt = fi.ModTime().UTC()
		}
		return nil
	})
	return v, err
}

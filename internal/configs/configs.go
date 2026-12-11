// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package configs keeps named sets of configuration files on the server and writes them on
// hosts (#106, ADR-0072): each host keeps a delivered set in <data-dir>/configs/<name>/, where
// its stacks mount the files from.
package configs

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
)

// Limits of a config.
const (
	MaxFiles     = 100
	MaxTotalSize = 1 << 20
	maxPath      = 255
	maxDepth     = 8
	maxDesc      = 500
	// DefaultMode is the permission of files without one: readable by containers' users.
	DefaultMode fs.FileMode = 0o644
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

// File is a file of a config.
type File struct {
	// Path is relative to the config's directory, e.g. nginx/default.conf.
	Path    string `json:"path"`
	Content []byte `json:"content"`
	// Mode is the permission bits; 0 is 0644.
	Mode uint32 `json:"mode"`
}

// FileInfo describes a file without its content.
type FileInfo struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode"`
}

// Config is a named set of files.
type Config struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Files       []FileInfo `json:"files"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// Input creates or replaces a config.
type Input struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Files       []File `json:"files"`
}

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errdefs.ErrInvalidArgument, fmt.Sprintf(format, a...))
}

// ValidName checks the name of a config, which names its directory on the hosts.
func ValidName(name string) error {
	if !nameRe.MatchString(name) {
		return bad("config name %q: lowercase letters, digits and . _ -, starting with a letter or digit, at most 63 characters", name)
	}
	return nil
}

// ValidFiles checks and normalizes the files of a config.
func ValidFiles(files []File) ([]File, error) {
	if len(files) == 0 {
		return nil, bad("a config needs at least one file")
	}
	if len(files) > MaxFiles {
		return nil, bad("at most %d files", MaxFiles)
	}
	seen := map[string]bool{}
	total := 0
	out := make([]File, 0, len(files))
	for _, f := range files {
		p, err := cleanPath(f.Path)
		if err != nil {
			return nil, err
		}
		if seen[p] {
			return nil, bad("file %q appears twice", p)
		}
		for q := range seen {
			if strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/") {
				return nil, bad("%q is both a file and a directory", min(p, q))
			}
		}
		seen[p] = true
		total += len(f.Content)
		if f.Mode == 0 {
			f.Mode = uint32(DefaultMode)
		}
		if f.Mode&^0o777 != 0 {
			return nil, bad("file %q: mode must be permission bits, e.g. 0644", p)
		}
		out = append(out, File{Path: p, Content: f.Content, Mode: f.Mode})
	}
	if total > MaxTotalSize {
		return nil, bad("the files are larger than %d KiB together", MaxTotalSize>>10)
	}
	return out, nil
}

// cleanPath accepts a relative path inside the config's directory.
func cleanPath(p string) (string, error) {
	if p == "" || len(p) > maxPath || !utf8.ValidString(p) || strings.ContainsAny(p, "\x00\\") {
		return "", bad("file path %q: 1 to %d characters, no backslash", p, maxPath)
	}
	c := path.Clean(p)
	if path.IsAbs(c) || c == "." || c == ".." || strings.HasPrefix(c, "../") || c != p {
		return "", bad("file path %q must be relative to the config's directory, without . or .. parts", p)
	}
	parts := strings.Split(c, "/")
	if len(parts) > maxDepth {
		return "", bad("file path %q is deeper than %d levels", p, maxDepth)
	}
	for _, part := range parts {
		if strings.HasPrefix(part, ".nerdui") {
			return "", bad("file path %q: names starting with .nerdui are reserved", p)
		}
	}
	return c, nil
}

// Service keeps configs in the server's database.
type Service struct {
	Store *store.Store
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// List returns every config with its files' sizes.
func (s *Service) List(ctx context.Context) ([]Config, error) {
	q := s.Store.Read()
	rows, err := q.ListConfigs(ctx)
	if err != nil {
		return nil, err
	}
	sizes, err := q.ListAllConfigFileSizes(ctx)
	if err != nil {
		return nil, err
	}
	files := map[int64][]FileInfo{}
	for _, f := range sizes {
		files[f.ConfigID] = append(files[f.ConfigID], FileInfo{Path: f.Path, Size: f.Size.Int64, Mode: perm(f.Mode)})
	}
	out := make([]Config, 0, len(rows))
	for _, r := range rows {
		out = append(out, view(r, files[r.ID]))
	}
	return out, nil
}

func view(r db.Config, files []FileInfo) Config {
	if files == nil {
		files = []FileInfo{}
	}
	return Config{
		ID: r.ID, Name: r.Name, Description: r.Description, Files: files, CreatedBy: r.CreatedBy,
		CreatedAt: time.Unix(r.CreatedAt, 0).UTC(), UpdatedAt: time.Unix(r.UpdatedAt, 0).UTC(),
	}
}

func notFound(id int64) error { return fmt.Errorf("%w: config %d", errdefs.ErrNotFound, id) }

// Get returns a config with the content of its files.
func (s *Service) Get(ctx context.Context, id int64) (Config, []File, error) {
	q := s.Store.Read()
	r, err := q.GetConfig(ctx, id)
	if store.IsNotFound(err) {
		return Config{}, nil, notFound(id)
	}
	if err != nil {
		return Config{}, nil, err
	}
	rows, err := q.ListConfigFiles(ctx, id)
	if err != nil {
		return Config{}, nil, err
	}
	files := make([]File, 0, len(rows))
	infos := make([]FileInfo, 0, len(rows))
	for _, f := range rows {
		files = append(files, File{Path: f.Path, Content: f.Content, Mode: perm(f.Mode)})
		infos = append(infos, FileInfo{Path: f.Path, Size: int64(len(f.Content)), Mode: perm(f.Mode)})
	}
	return view(r, infos), files, nil
}

func (in *Input) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if err := ValidName(in.Name); err != nil {
		return err
	}
	if len(in.Description) > maxDesc {
		return bad("the description is at most %d characters", maxDesc)
	}
	files, err := ValidFiles(in.Files)
	if err != nil {
		return err
	}
	in.Files = files
	return nil
}

// Save creates a config (id 0) or replaces one.
func (s *Service) Save(ctx context.Context, id int64, in Input, user string) (Config, error) {
	if err := in.normalize(); err != nil {
		return Config{}, err
	}
	now := s.now().Unix()
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if id == 0 {
			r, err := q.CreateConfig(ctx, db.CreateConfigParams{Name: in.Name, Description: in.Description, CreatedBy: user, Now: now})
			if err != nil {
				return err
			}
			id = r.ID
		} else {
			if _, err := q.UpdateConfig(ctx, db.UpdateConfigParams{ID: id, Name: in.Name, Description: in.Description, Now: now}); err != nil {
				return err
			}
			if err := q.DeleteConfigFiles(ctx, id); err != nil {
				return err
			}
		}
		for _, f := range in.Files {
			if err := q.AddConfigFile(ctx, db.AddConfigFileParams{ConfigID: id, Path: f.Path, Content: f.Content, Mode: int64(f.Mode)}); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case store.IsNotFound(err):
		return Config{}, notFound(id)
	case store.IsUniqueViolation(err):
		return Config{}, fmt.Errorf("%w: a config named %q exists", errdefs.ErrAlreadyExists, in.Name)
	case err != nil:
		return Config{}, err
	}
	c, _, err := s.Get(ctx, id)
	return c, err
}

// Delete removes a config from the server; hosts keep what was delivered.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.Store.Write().DeleteConfig(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound(id)
	}
	return nil
}

// perm returns stored permission bits, which were checked when saved.
func perm(m int64) uint32 { return uint32(m & 0o777) } //nolint:gosec // G115: masked to 9 bits

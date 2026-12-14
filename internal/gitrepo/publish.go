// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// Publication replaces directories of a branch with files and pushes the result (#41).
type Publication struct {
	// Branch is the branch to commit to; it is created when missing.
	Branch string
	// Dirs are replaced: everything under them is removed before Files are written. Files
	// outside them stay as they are.
	Dirs []string
	// Files are relative paths with slashes and their content.
	Files   map[string][]byte
	Message string
	Name    string
	Email   string
	Now     time.Time
}

// Publish commits a publication on top of the branch and pushes it, in work, a directory that
// must not exist and is removed afterwards. It reports false without committing when nothing
// changed. A push that loses a race with another one is tried again once.
func Publish(ctx context.Context, work string, o Options, p Publication) (Commit, bool, error) {
	if err := ValidateURL(o.URL, o.AllowFile); err != nil {
		return Commit{}, false, err
	}
	if p.Branch == "" || strings.HasPrefix(p.Branch, "refs/") || ValidateRef(p.Branch) != nil {
		return Commit{}, false, fmt.Errorf("%w: branch %q", errdefs.ErrInvalidArgument, p.Branch)
	}
	for name := range p.Files {
		if !inside(name, p.Dirs) {
			return Commit{}, false, fmt.Errorf("%w: %s is outside the published directories", errdefs.ErrInvalidArgument, name)
		}
	}
	var c Commit
	var changed bool
	var err error
	for attempt := range 2 {
		c, changed, err = publishOnce(ctx, work, o, p)
		removeAll(work)
		if err == nil || !errors.Is(err, git.ErrNonFastForwardUpdate) || attempt == 1 {
			break
		}
	}
	return c, changed, clean(err, o)
}

// inside reports whether a clean relative path is under one of dirs.
func inside(name string, dirs []string) bool {
	c := path.Clean(name)
	if c != name || path.IsAbs(c) || c == "." || strings.HasPrefix(c, "../") {
		return false
	}
	return slices.ContainsFunc(dirs, func(d string) bool { return strings.HasPrefix(c, strings.TrimSuffix(d, "/")+"/") })
}

func publishOnce(ctx context.Context, work string, o Options, p Publication) (Commit, bool, error) {
	auth, err := o.auth(ctx)
	if err != nil {
		return Commit{}, false, err
	}
	branch := plumbing.NewBranchReferenceName(p.Branch)
	repo, err := git.PlainCloneContext(ctx, work, false, &git.CloneOptions{
		URL: o.URL, Auth: auth, ReferenceName: branch, SingleBranch: true, Depth: 1,
		Tags: git.NoTags, RecurseSubmodules: git.NoRecurseSubmodules,
	})
	if err == nil {
		if _, herr := repo.Head(); herr != nil {
			err = herr
		}
	}
	if err != nil {
		// An empty repository, or one without the branch: start the branch here.
		if !errors.Is(err, transport.ErrEmptyRemoteRepository) && !isRefNotFound(err) {
			return Commit{}, false, err
		}
		removeAll(work)
		if repo, err = git.PlainInit(work, false); err != nil {
			return Commit{}, false, err
		}
		if _, err := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{o.URL}}); err != nil {
			return Commit{}, false, err
		}
		if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, branch)); err != nil {
			return Commit{}, false, err
		}
	}
	wt, err := repo.Worktree()
	if err != nil {
		return Commit{}, false, err
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		return Commit{}, false, err
	}
	defer root.Close() //nolint:errcheck // read-only handle
	for _, d := range p.Dirs {
		if err := root.RemoveAll(strings.TrimSuffix(d, "/")); err != nil {
			return Commit{}, false, err
		}
	}
	for name, content := range p.Files {
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return Commit{}, false, err
		}
		if err := root.WriteFile(name, content, 0o644); err != nil {
			return Commit{}, false, err
		}
	}
	if err := wt.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return Commit{}, false, err
	}
	status, err := wt.Status()
	if err != nil {
		return Commit{}, false, err
	}
	if status.IsClean() {
		head, err := repo.Head()
		if err != nil {
			return Commit{}, false, err
		}
		c, err := commitOf(repo, head.Hash())
		return c, false, err
	}
	sig := &object.Signature{Name: p.Name, Email: p.Email, When: p.Now}
	hash, err := wt.Commit(p.Message, &git.CommitOptions{Author: sig, Committer: sig})
	if err != nil {
		return Commit{}, false, err
	}
	refspec := config.RefSpec(branch.String() + ":" + branch.String())
	if err := repo.PushContext(ctx, &git.PushOptions{RemoteName: "origin", Auth: auth, RefSpecs: []config.RefSpec{refspec}}); err != nil {
		return Commit{}, false, err
	}
	c, err := commitOf(repo, hash)
	return c, true, err
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/gitrepo"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/stacks"
)

// StackExport is the configuration of a stack without secrets (#41, ADR-0075).
type StackExport struct {
	Name string `json:"name" yaml:"name"`
	Mode string `json:"mode" yaml:"mode"`
	// ComposeFile and Compose are the compose file of managed and adopted stacks; a Git
	// stack's comes from its repository.
	ComposeFile string `json:"composeFile,omitempty" yaml:"-"`
	Compose     string `json:"compose,omitempty" yaml:"-"`
	// Git is the source of a Git stack.
	Git *StackExportGit `json:"git,omitempty" yaml:"git,omitempty"`
	// Variables are the values of non-secret variables; Secrets only the names of secret ones.
	Variables map[string]string `json:"variables,omitempty" yaml:"variables,omitempty"`
	Secrets   []string          `json:"secrets,omitempty" yaml:"secrets,omitempty"`
	// EnvKeys are the names set in the stack's .env file, without values.
	EnvKeys []string `json:"envKeys,omitempty" yaml:"envKeys,omitempty"`
}

// StackExportGit is where a Git stack comes from.
type StackExportGit struct {
	URL         string `json:"url" yaml:"url"`
	Ref         string `json:"ref,omitempty" yaml:"ref,omitempty"`
	ComposePath string `json:"composePath,omitempty" yaml:"composePath,omitempty"`
	AutoUpdate  string `json:"autoUpdate,omitempty" yaml:"autoUpdate,omitempty"`
}

// exportStacks answers GET /api/v1/environments/{env}/stacks-export: the configuration of the
// host's stacks without secrets, for backups to Git (#41). A remote host's agent answers.
func (h *Handler) exportStacks(w http.ResponseWriter, r *http.Request) {
	if h.Stacks == nil {
		httpjson.Write(w, http.StatusOK, map[string]any{"stacks": []StackExport{}})
		return
	}
	ctx := r.Context()
	defs, err := h.Stacks.Definitions(ctx)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	out := make([]StackExport, 0, len(defs))
	for _, def := range defs {
		e := StackExport{Name: def.Name, Mode: def.Mode}
		if def.Mode == stacks.ModeGit {
			if h.GitStacks != nil {
				if g, err := h.GitStacks.Get(ctx, def.Name); err == nil {
					e.Git = &StackExportGit{URL: g.Url, Ref: g.Ref, ComposePath: g.ComposePath, AutoUpdate: g.AutoUpdate}
				}
			}
		} else if def.File != "" {
			if f, err := stacks.ReadFile(def, stacks.FileCompose); err == nil {
				e.ComposeFile, e.Compose = path.Base(f.Name), f.Content
			}
		}
		if f, err := stacks.ReadFile(def, stacks.FileEnv); err == nil {
			e.EnvKeys = envKeys(f.Content)
		}
		if h.Variables != nil {
			vars, err := h.Variables.List(ctx, def.Name)
			if err != nil {
				httpjson.WriteErr(w, r, h.Logger, err)
				return
			}
			for _, v := range vars {
				if v.Secret {
					e.Secrets = append(e.Secrets, v.Name)
					continue
				}
				if e.Variables == nil {
					e.Variables = map[string]string{}
				}
				e.Variables[v.Name] = v.Value
			}
		}
		out = append(out, e)
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"stacks": out})
}

// envKeys returns the names an .env file sets, never their values.
func envKeys(content string) []string {
	var keys []string
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		if k, _, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) != "" {
			keys = append(keys, strings.TrimSpace(k))
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// StackRepo is where the configuration of stacks is published (#41).
type StackRepo struct {
	Options gitrepo.Options
	Branch  string
	// Path is the directory in the repository, empty for its root.
	Path string
}

// PublishStacks collects the configuration of the stacks of every reachable environment and
// commits it to a repository: <path>/<environment>/stacks/<stack>/ with the compose file and
// stack.yaml. Environments that cannot be reached keep what the repository has for them.
func (h *Handler) PublishStacks(ctx context.Context, repo StackRepo, now time.Time, out io.Writer) (gitrepo.Commit, bool, error) {
	if h.Local == nil {
		return gitrepo.Commit{}, false, fmt.Errorf("publishing stacks is not available")
	}
	envs, err := h.reachableEnvironments(ctx)
	if err != nil {
		return gitrepo.Commit{}, false, err
	}
	op := &groupOp{h: h, user: "nerdui (scheduler)", userID: "0", out: out}
	files := map[string][]byte{}
	var dirs, done []string
	base := strings.Trim(repo.Path, "/")
	join := func(parts ...string) string {
		if base != "" {
			parts = append([]string{base}, parts...)
		}
		return path.Join(parts...)
	}
	for _, env := range envs {
		var list struct {
			Stacks []StackExport `json:"stacks"`
		}
		if _, err := op.call(ctx, http.MethodGet, "/api/v1/environments/"+url.PathEscape(env)+"/stacks-export", nil, &list); err != nil {
			_, _ = fmt.Fprintf(out, "%s: skipped, %v\r\n", env, err)
			continue
		}
		dirs = append(dirs, join(env, "stacks"))
		done = append(done, env)
		for _, s := range list.Stacks {
			dir := join(env, "stacks", s.Name)
			if s.Compose != "" {
				files[dir+"/"+s.ComposeFile] = []byte(s.Compose)
			}
			var b bytes.Buffer
			enc := yaml.NewEncoder(&b)
			enc.SetIndent(2)
			if err := enc.Encode(s); err != nil {
				return gitrepo.Commit{}, false, err
			}
			files[dir+"/stack.yaml"] = append([]byte("# Configuration of a nerdui stack, without secret values (ADR-0075).\n"), b.Bytes()...)
		}
		_, _ = fmt.Fprintf(out, "%s: %d stacks\r\n", env, len(list.Stacks))
	}
	if len(dirs) == 0 {
		return gitrepo.Commit{}, false, fmt.Errorf("no environment could be exported")
	}
	work, err := os.MkdirTemp("", "nerdui-publish-")
	if err != nil {
		return gitrepo.Commit{}, false, err
	}
	_ = os.Remove(work) // Publish clones into a path that does not exist
	c, changed, err := gitrepo.Publish(ctx, work, repo.Options, gitrepo.Publication{
		Branch: repo.Branch, Dirs: dirs, Files: files, Now: now,
		Message: "nerdui: configuration of stacks (" + strings.Join(done, ", ") + ")",
		Name:    "nerdui", Email: "nerdui@localhost",
	})
	if err != nil {
		return c, false, err
	}
	if changed {
		_, _ = fmt.Fprintf(out, "Committed %s to %s\r\n", c.Hash[:min(7, len(c.Hash))], repo.Branch)
	} else {
		_, _ = fmt.Fprintf(out, "No changes since %s\r\n", c.Hash[:min(7, len(c.Hash))])
	}
	return c, changed, nil
}

// reachableEnvironments lists the local environment and the remote ones with a connected,
// compatible agent.
func (h *Handler) reachableEnvironments(ctx context.Context) ([]string, error) {
	var out []string
	for _, e := range h.Envs.List() {
		if e.Kind != environment.KindAgent {
			out = append(out, e.ID)
		}
	}
	if h.EnvStore != nil && h.Agents != nil {
		stored, err := h.EnvStore.ListEnvironments(ctx)
		if err != nil {
			return nil, err
		}
		for _, e := range stored {
			if st := h.Agents.Status(e.ID); st.Online && st.Compatible {
				out = append(out, e.ID)
			}
		}
	}
	return out, nil
}

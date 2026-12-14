// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package gitops reads the desired configuration of stacks from a repository (the layout of
// ADR-0075) and compares it with what the hosts have (#40, ADR-0076).
package gitops

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Stack modes, as in the stacks package.
const (
	ModeManaged  = "managed"
	ModeExternal = "external"
	ModeGit      = "git"
)

// Stack is the configuration of a stack: as written to the repository (stack.yaml and the
// compose file), or as a host reports it.
type Stack struct {
	Name        string            `json:"name" yaml:"name"`
	Mode        string            `json:"mode" yaml:"mode"`
	ComposeFile string            `json:"composeFile,omitempty" yaml:"-"`
	Compose     string            `json:"compose,omitempty" yaml:"-"`
	Git         *Git              `json:"git,omitempty" yaml:"git,omitempty"`
	Variables   map[string]string `json:"variables,omitempty" yaml:"variables,omitempty"`
	Secrets     []string          `json:"secrets,omitempty" yaml:"secrets,omitempty"`
	EnvKeys     []string          `json:"envKeys,omitempty" yaml:"envKeys,omitempty"`
}

// Git is the source of a Git stack.
type Git struct {
	URL         string `json:"url" yaml:"url"`
	Ref         string `json:"ref,omitempty" yaml:"ref,omitempty"`
	ComposePath string `json:"composePath,omitempty" yaml:"composePath,omitempty"`
	AutoUpdate  string `json:"autoUpdate,omitempty" yaml:"autoUpdate,omitempty"`
}

// composeNames are the compose files a stack directory may have.
var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// Load reads <dir>/<environment>/stacks/<stack>/ of a checked-out repository: the desired
// stacks of each environment.
func Load(dir string) (map[string][]Stack, error) {
	out := map[string][]Stack{}
	envs, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range envs {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		stacksDir := filepath.Join(dir, e.Name(), "stacks")
		entries, err := os.ReadDir(stacksDir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var list []Stack
		for _, s := range entries {
			if !s.IsDir() {
				continue
			}
			st, err := loadStack(filepath.Join(stacksDir, s.Name()), s.Name())
			if err != nil {
				return nil, fmt.Errorf("%s/stacks/%s: %w", e.Name(), s.Name(), err)
			}
			list = append(list, st)
		}
		out[e.Name()] = list
	}
	return out, nil
}

func loadStack(dir, name string) (Stack, error) {
	s := Stack{Name: name, Mode: ModeManaged}
	b, err := os.ReadFile(filepath.Join(dir, "stack.yaml")) //nolint:gosec // G304: a file of the checked-out repository
	switch {
	case err == nil:
		if err := yaml.Unmarshal(b, &s); err != nil {
			return s, fmt.Errorf("stack.yaml: %w", err)
		}
		s.Name = name // the directory names the stack
	case !os.IsNotExist(err):
		return s, err
	}
	if s.Mode == ModeGit {
		if s.Git == nil || s.Git.URL == "" {
			return s, fmt.Errorf("a Git stack needs git.url in stack.yaml")
		}
		return s, nil
	}
	for _, n := range composeNames {
		b, err := os.ReadFile(filepath.Join(dir, n)) //nolint:gosec // G304: a file of the checked-out repository
		if err == nil {
			s.ComposeFile, s.Compose = n, string(b)
			return s, nil
		}
		if !os.IsNotExist(err) {
			return s, err
		}
	}
	return s, fmt.Errorf("no compose file (%s)", strings.Join(composeNames, ", "))
}

// Change actions.
const (
	ActionCreate = "create"
	ActionUpdate = "update"
	// ActionExtra is a stack the host has but the repository does not: removed only on request.
	ActionExtra = "extra"
	// ActionConflict cannot be applied, e.g. a stack that is a Git stack on one side only.
	ActionConflict = "conflict"
)

// Change is what applying would do to one stack.
type Change struct {
	Environment string   `json:"environment"`
	Stack       string   `json:"stack"`
	Action      string   `json:"action"`
	Details     []string `json:"details"`
	// MissingSecrets are secret variables the repository names but the host does not have:
	// set them on the host; applying does not need them.
	MissingSecrets []string `json:"missingSecrets,omitempty"`
}

// Diff compares the desired stacks of an environment with the host's and lists the changes,
// sorted by stack; unchanged stacks are left out.
func Diff(env string, desired, current []Stack) []Change {
	cur := map[string]Stack{}
	for _, s := range current {
		cur[s.Name] = s
	}
	var out []Change
	seen := map[string]bool{}
	for _, d := range desired {
		seen[d.Name] = true
		c, ok := cur[d.Name]
		ch := Change{Environment: env, Stack: d.Name, Details: []string{}}
		if !ok {
			ch.Action = ActionCreate
			if d.Mode == ModeGit {
				ch.Details = append(ch.Details, "clone "+d.Git.URL+refSuffix(d.Git.Ref))
			} else {
				ch.Details = append(ch.Details, "write "+d.ComposeFile)
			}
			for _, k := range slices.Sorted(maps.Keys(d.Variables)) {
				ch.Details = append(ch.Details, "set variable "+k)
			}
			ch.MissingSecrets = slices.Clone(d.Secrets)
			out = append(out, ch)
			continue
		}
		if (d.Mode == ModeGit) != (c.Mode == ModeGit) {
			ch.Action = ActionConflict
			ch.Details = append(ch.Details, fmt.Sprintf("the repository has a %s stack, the host a %s one", d.Mode, c.Mode))
			out = append(out, ch)
			continue
		}
		if d.Mode == ModeGit {
			if c.Git != nil && (d.Git.URL != c.Git.URL || d.Git.Ref != c.Git.Ref || d.Git.ComposePath != c.Git.ComposePath) {
				ch.Action = ActionConflict
				ch.Details = append(ch.Details, "the Git source differs: change it on the host")
			}
		} else if strings.TrimSpace(d.Compose) != strings.TrimSpace(c.Compose) {
			ch.Details = append(ch.Details, "update "+nonEmpty(c.ComposeFile, d.ComposeFile))
		}
		for _, k := range slices.Sorted(maps.Keys(d.Variables)) {
			if v, ok := c.Variables[k]; !ok || v != d.Variables[k] {
				if slices.Contains(c.Secrets, k) {
					ch.Details = append(ch.Details, "variable "+k+" is secret on the host: kept")
					continue
				}
				ch.Details = append(ch.Details, "set variable "+k)
			}
		}
		for _, k := range d.Secrets {
			if !slices.Contains(c.Secrets, k) {
				ch.MissingSecrets = append(ch.MissingSecrets, k)
			}
		}
		if ch.Action == "" && (len(ch.Details) > 0 || len(ch.MissingSecrets) > 0) {
			ch.Action = ActionUpdate
		}
		if ch.Action != "" {
			out = append(out, ch)
		}
	}
	for _, c := range current {
		if !seen[c.Name] {
			out = append(out, Change{Environment: env, Stack: c.Name, Action: ActionExtra, Details: []string{"not in the repository"}})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Stack < out[j].Stack })
	return out
}

func refSuffix(ref string) string {
	if ref == "" {
		return ""
	}
	return " (" + ref + ")"
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

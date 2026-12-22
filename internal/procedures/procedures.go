// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package procedures keeps and runs procedures (#83, ADR-0081): named chains of stages run one
// after another, each a set of steps run at the same time, such as "pull and build, then
// deploy, then notify". A step works on one environment or every environment of a group, and
// on a stack or container by name or by a pattern.
package procedures

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/authz"
)

// Step kinds.
const (
	KindStack      = "stack"
	KindContainer  = "container"
	KindImagePull  = "image.pull"
	KindImageBuild = "image.build"
	KindHostScript = "host.script"
	KindNotify     = "notify"
	// KindScript runs JavaScript with a client of the API (#84, ADR-0082).
	KindScript = "script"
)

// Kinds lists the step kinds.
var Kinds = []string{KindStack, KindContainer, KindImagePull, KindImageBuild, KindHostScript, KindNotify, KindScript}

// Stack actions: compose operations, plus redeploy (pull and recreate changed containers) and
// git-pull (pull a Git stack and redeploy it when it changed).
var StackActions = []string{"up", "down", "start", "stop", "restart", "pull", "redeploy", "git-pull"}

// ContainerActions: redeploy pulls the image and recreates the container with its settings.
var ContainerActions = []string{"start", "stop", "restart", "redeploy"}

// Limits.
const (
	MaxStages      = 20
	MaxSteps       = 20 // per stage
	maxName        = 100
	maxDescription = 1000
	maxScript      = 64 << 10
	maxMessage     = 2000
	maxTimeout     = 86400
)

// Procedure is a stored procedure. Keep in sync with api/openapi.yaml.
type Procedure struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Stages      []Stage `json:"stages"`
	// Owner saved it last; scheduled and webhook runs act as the owner (ADR-0081).
	Owner      string `json:"owner"`
	OwnerID    int64  `json:"ownerId,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	LastRunAt  string `json:"lastRunAt,omitempty"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastJob    string `json:"lastJob,omitempty"`
}

// Stage is a set of steps that run at the same time; the next stage starts when all its
// steps are done.
type Stage struct {
	Name     string `json:"name,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Steps    []Step `json:"steps"`
}

// Step is one operation. Which fields apply depends on Kind.
type Step struct {
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind"`
	Disabled bool   `json:"disabled,omitempty"`
	// ContinueOnError lets the procedure go on when this step fails.
	ContinueOnError bool `json:"continueOnError,omitempty"`

	// Where: one environment, or every environment of a group (not for notify).
	Environment string `json:"environment,omitempty"`
	Group       int64  `json:"group,omitempty"`
	Namespace   string `json:"namespace,omitempty"`

	// stack, container: a name or a pattern ("web-*") and the action.
	Target string `json:"target,omitempty"`
	Action string `json:"action,omitempty"`

	// image.pull
	Reference string `json:"reference,omitempty"`
	// image.build: the build request of the API (source dockerfile or git).
	Build json.RawMessage `json:"build,omitempty"`

	// host.script: a shell script; script: JavaScript.
	Script  string `json:"script,omitempty"`
	Timeout int    `json:"timeout,omitempty"`

	// notify
	Title    string `json:"title,omitempty"`
	Message  string `json:"message,omitempty"`
	Severity string `json:"severity,omitempty"`
}

// Label names a step in output: its name, else what it does.
func (s Step) Label() string {
	if s.Name != "" {
		return s.Name
	}
	switch s.Kind {
	case KindStack, KindContainer:
		return s.Kind + " " + s.Target + " " + s.Action
	case KindImagePull:
		return "pull " + s.Reference
	case KindImageBuild:
		return "build image"
	case KindHostScript:
		return "host script"
	case KindNotify:
		return "notify " + s.Title
	case KindScript:
		return "script"
	}
	return s.Kind
}

// IsPattern reports whether a target is a pattern rather than a name.
func IsPattern(target string) bool { return strings.ContainsAny(target, "*?[") }

// Match reports whether a name matches a target: equal, or matching its pattern.
func Match(target, name string) bool {
	if !IsPattern(target) {
		return target == name
	}
	ok, err := path.Match(target, name)
	return err == nil && ok
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errdefs.ErrInvalidArgument, fmt.Sprintf(format, args...))
}

// Validate checks a procedure's name and stages.
func (p *Procedure) Validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || utf8.RuneCountInString(p.Name) > maxName {
		return invalid("name must be 1 to %d characters", maxName)
	}
	if utf8.RuneCountInString(p.Description) > maxDescription {
		return invalid("description must be at most %d characters", maxDescription)
	}
	if len(p.Stages) == 0 || len(p.Stages) > MaxStages {
		return invalid("a procedure has 1 to %d stages", MaxStages)
	}
	for i := range p.Stages {
		st := &p.Stages[i]
		if len(st.Steps) == 0 || len(st.Steps) > MaxSteps {
			return invalid("stage %d: a stage has 1 to %d steps", i+1, MaxSteps)
		}
		if utf8.RuneCountInString(st.Name) > maxName {
			return invalid("stage %d: name too long", i+1)
		}
		for j := range st.Steps {
			if err := st.Steps[j].validate(); err != nil {
				return invalid("stage %d, step %d: %v", i+1, j+1, err)
			}
		}
	}
	return nil
}

func (s *Step) validate() error {
	if utf8.RuneCountInString(s.Name) > maxName {
		return fmt.Errorf("name too long")
	}
	if s.Kind != KindNotify && s.Kind != KindScript {
		if (s.Environment == "") == (s.Group == 0) {
			return fmt.Errorf("choose an environment or a group")
		}
	}
	switch s.Kind {
	case KindStack:
		if !slices.Contains(StackActions, s.Action) {
			return fmt.Errorf("action must be one of %s", strings.Join(StackActions, ", "))
		}
		return validTarget(s.Target)
	case KindContainer:
		if !slices.Contains(ContainerActions, s.Action) {
			return fmt.Errorf("action must be one of %s", strings.Join(ContainerActions, ", "))
		}
		return validTarget(s.Target)
	case KindImagePull:
		if strings.TrimSpace(s.Reference) == "" {
			return fmt.Errorf("an image reference is required")
		}
	case KindImageBuild:
		var b struct {
			Source string `json:"source"`
		}
		if len(s.Build) == 0 || json.Unmarshal(s.Build, &b) != nil {
			return fmt.Errorf("a build request is required")
		}
		if b.Source != "dockerfile" && b.Source != "git" {
			return fmt.Errorf("a build's source must be dockerfile or git")
		}
	case KindHostScript:
		if strings.TrimSpace(s.Script) == "" || len(s.Script) > maxScript {
			return fmt.Errorf("a script of 1 byte to 64 KiB is required")
		}
		if s.Timeout < 0 || s.Timeout > maxTimeout {
			return fmt.Errorf("timeout must be 0 to %d seconds", maxTimeout)
		}
	case KindNotify:
		if strings.TrimSpace(s.Title) == "" || utf8.RuneCountInString(s.Title) > maxName ||
			utf8.RuneCountInString(s.Message) > maxMessage {
			return fmt.Errorf("a title of up to %d characters and a message of up to %d are required", maxName, maxMessage)
		}
		if s.Severity == "" {
			s.Severity = "info"
		}
		if !slices.Contains([]string{"info", "warning", "critical"}, s.Severity) {
			return fmt.Errorf("severity must be info, warning or critical")
		}
		s.Environment, s.Group = "", 0
	case KindScript:
		if strings.TrimSpace(s.Script) == "" || len(s.Script) > maxScript {
			return fmt.Errorf("a script of 1 byte to 64 KiB is required")
		}
		if s.Timeout < 0 || s.Timeout > maxTimeout {
			return fmt.Errorf("timeout must be 0 to %d seconds", maxTimeout)
		}
		if err := CompileScript(s.Script); err != nil {
			return err
		}
		s.Environment, s.Group, s.Namespace = "", 0, ""
	default:
		return fmt.Errorf("kind must be one of %s", strings.Join(Kinds, ", "))
	}
	return nil
}

func validTarget(t string) error {
	if strings.TrimSpace(t) == "" || len(t) > 200 {
		return fmt.Errorf("a name or pattern is required")
	}
	if _, err := path.Match(t, ""); err != nil {
		return fmt.Errorf("bad pattern %q", t)
	}
	return nil
}

// Permissions returns what running a step needs besides procedures:run.
func (s Step) Permissions() []authz.Action {
	switch s.Kind {
	case KindStack:
		return []authz.Action{authz.StacksRead, authz.StacksDeploy}
	case KindContainer:
		if s.Action == "redeploy" {
			return []authz.Action{authz.ContainersRead, authz.ContainersWrite}
		}
		return []authz.Action{authz.ContainersRead, authz.ContainersOperate}
	case KindImagePull, KindImageBuild:
		return []authz.Action{authz.ImagesWrite}
	case KindHostScript:
		return []authz.Action{authz.HostExec}
	}
	return nil
}

// Permissions returns what running the procedure needs, its enabled steps' and
// procedures:run.
func (p Procedure) Permissions() []authz.Action {
	out := []authz.Action{authz.ProceduresRun}
	for _, st := range p.Stages {
		if st.Disabled {
			continue
		}
		for _, s := range st.Steps {
			if s.Disabled {
				continue
			}
			for _, a := range s.Permissions() {
				if !slices.Contains(out, a) {
					out = append(out, a)
				}
			}
		}
	}
	return out
}

// Missing returns the permissions of p that allowed refuses.
func (p Procedure) Missing(allowed func(authz.Action) bool) []authz.Action {
	var out []authz.Action
	for _, a := range p.Permissions() {
		if !allowed(a) {
			out = append(out, a)
		}
	}
	return out
}

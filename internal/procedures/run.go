// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package procedures

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sync"
)

// Executor does a run's work through the server's API, as the user the run acts for.
type Executor interface {
	// Members returns the environments of a group.
	Members(ctx context.Context, group int64) ([]string, error)
	// Call sends a request to the server's API; out (when not nil) receives the JSON answer.
	Call(ctx context.Context, method, path string, body, out any) error
	// WaitJob waits until a job of an environment ends and returns its error when it failed.
	WaitJob(ctx context.Context, env, id string) error
	// Notify sends a notification to the channels subscribed to procedures.
	Notify(ctx context.Context, procedure, title, message, severity string)
	// Request is a script's call of the API (an absolute path, with its query): checked against
	// the permissions of the run's user, never administration; it returns the JSON answer.
	Request(ctx context.Context, method, path string, body any) (any, error)
}

// itemParallel bounds the environments and targets of one step worked on at once.
const itemParallel = 4

// Runner runs one procedure, writing its progress to Out.
type Runner struct {
	Procedure Procedure
	Exec      Executor

	mu  sync.Mutex
	out io.Writer
}

func (r *Runner) logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = fmt.Fprintf(r.out, format+"\r\n", args...)
}

// Run runs the stages in order; a stage whose step failed (without ContinueOnError) stops
// the procedure.
func (r *Runner) Run(ctx context.Context, out io.Writer) error {
	r.out = out
	failed := 0
	for i, st := range r.Procedure.Stages {
		name := st.Name
		if name == "" {
			name = fmt.Sprintf("Stage %d", i+1)
		}
		if st.Disabled {
			r.logf("\x1b[2m== %s: disabled\x1b[0m", name)
			continue
		}
		r.logf("\x1b[1m== %s\x1b[0m", name)
		errs := make([]error, len(st.Steps))
		var wg sync.WaitGroup
		for j, step := range st.Steps {
			if step.Disabled {
				r.logf("\x1b[2m-- %s: disabled\x1b[0m", step.Label())
				continue
			}
			wg.Go(func() { errs[j] = r.step(ctx, step) })
		}
		wg.Wait()
		stop := false
		for j, err := range errs {
			if err == nil {
				continue
			}
			failed++
			step := st.Steps[j]
			r.logf("\x1b[31m-- %s failed: %v\x1b[0m", step.Label(), err)
			if !step.ContinueOnError {
				stop = true
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if stop {
			return fmt.Errorf("%s failed", name)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d step(s) failed", failed)
	}
	return nil
}

// step runs one step on each of its environments (and matching targets).
func (r *Runner) step(ctx context.Context, s Step) error {
	r.logf("-- %s", s.Label())
	switch s.Kind {
	case KindNotify:
		r.Exec.Notify(ctx, r.Procedure.Name, s.Title, s.Message, s.Severity)
		return nil
	case KindScript:
		return r.runScript(ctx, s)
	}
	envs := []string{s.Environment}
	if s.Group != 0 {
		var err error
		if envs, err = r.Exec.Members(ctx, s.Group); err != nil {
			return err
		}
		if len(envs) == 0 {
			r.logf("   group %d has no environments", s.Group)
			return nil
		}
	}
	type item struct{ env, target string }
	var items []item
	for _, env := range envs {
		targets, err := r.targets(ctx, s, env)
		if err != nil {
			return fmt.Errorf("%s: %w", env, err)
		}
		if len(targets) == 0 && (s.Kind == KindStack || s.Kind == KindContainer) {
			r.logf("   [%s] nothing matches %q", env, s.Target)
		}
		for _, t := range targets {
			items = append(items, item{env, t})
		}
	}
	errs := make([]error, len(items))
	sem := make(chan struct{}, itemParallel)
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			where := it.env
			if it.target != "" {
				where += " " + shortTarget(it.target)
			}
			if err := r.item(ctx, s, it.env, it.target); err != nil {
				errs[i] = fmt.Errorf("%s: %w", where, err)
				r.logf("   [%s] \x1b[31m%v\x1b[0m", where, err)
				return
			}
			r.logf("   [%s] \x1b[32mdone\x1b[0m", where)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// shortTarget shortens container IDs as nerdctl does.
func shortTarget(t string) string {
	if len(t) == 64 {
		return t[:12]
	}
	return t
}

func (s Step) envPath(env string, rest string) string {
	p := "/api/v1/environments/" + url.PathEscape(env) + "/" + rest
	if s.Namespace != "" {
		p += "?namespace=" + url.QueryEscape(s.Namespace)
	}
	return p
}

// targets lists what a step works on in an environment: stacks or containers by name or
// pattern (containers by ID), else one item.
func (r *Runner) targets(ctx context.Context, s Step, env string) ([]string, error) {
	switch s.Kind {
	case KindStack:
		if !IsPattern(s.Target) {
			return []string{s.Target}, nil
		}
		var out struct {
			Stacks []struct {
				Name string `json:"name"`
			} `json:"stacks"`
		}
		if err := r.Exec.Call(ctx, "GET", s.envPath(env, "stacks"), nil, &out); err != nil {
			return nil, err
		}
		var names []string
		for _, st := range out.Stacks {
			if Match(s.Target, st.Name) {
				names = append(names, st.Name)
			}
		}
		return names, nil
	case KindContainer:
		var out struct {
			Containers []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"containers"`
		}
		if err := r.Exec.Call(ctx, "GET", s.envPath(env, "containers"), nil, &out); err != nil {
			return nil, err
		}
		var ids []string
		for _, c := range out.Containers {
			if c.ID == s.Target || Match(s.Target, c.Name) {
				ids = append(ids, c.ID)
			}
		}
		if len(ids) == 0 && !IsPattern(s.Target) {
			return nil, fmt.Errorf("no container %q", s.Target)
		}
		return ids, nil
	}
	return []string{""}, nil
}

type jobAnswer struct {
	Job struct {
		ID string `json:"id"`
	} `json:"job"`
}

// item runs a step on one environment and target, waiting for the job it starts.
func (r *Runner) item(ctx context.Context, s Step, env, target string) error {
	var method, p string
	var body any
	job := true
	switch s.Kind {
	case KindStack:
		method, body = "POST", map[string]any{}
		name := url.PathEscape(target)
		switch s.Action {
		case "redeploy":
			p, body = s.envPath(env, "stacks/"+name+"/up"), map[string]any{"pull": true}
		case "git-pull":
			p, body = s.envPath(env, "stacks/"+name+"/git/pull"), map[string]any{"redeploy": true, "pull": true}
		default:
			p = s.envPath(env, "stacks/"+name+"/"+s.Action)
		}
	case KindContainer:
		id := url.PathEscape(target)
		if s.Action != "redeploy" {
			job = false
			method, p = "POST", s.envPath(env, "containers/"+id+"/"+s.Action)
			break
		}
		var spec struct {
			Spec map[string]any `json:"spec"`
		}
		if err := r.Exec.Call(ctx, "GET", s.envPath(env, "containers/"+id+"/spec"), nil, &spec); err != nil {
			return err
		}
		spec.Spec["pull"] = true
		method, p, body = "POST", s.envPath(env, "containers/"+id+"/recreate"), spec.Spec
	case KindImagePull:
		method, p, body = "POST", s.envPath(env, "images/pull"), map[string]any{"reference": s.Reference}
	case KindImageBuild:
		method, p, body = "POST", s.envPath(env, "images/build"), s.Build
	case KindHostScript:
		b := map[string]any{"script": s.Script}
		if s.Timeout > 0 {
			b["timeout"] = s.Timeout
		}
		method, p, body = "POST", s.envPath(env, "host/script"), b
	default:
		return fmt.Errorf("unknown step kind %q", s.Kind)
	}
	if !job {
		return r.Exec.Call(ctx, method, p, body, nil)
	}
	var ans jobAnswer
	if err := r.Exec.Call(ctx, method, p, body, &ans); err != nil {
		return err
	}
	if ans.Job.ID == "" {
		return errors.New("the operation started no job")
	}
	return r.Exec.WaitJob(ctx, env, ans.Job.ID)
}

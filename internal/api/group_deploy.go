// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	nsids "github.com/containerd/containerd/v2/pkg/identifiers"
	"github.com/containerd/errdefs"
	"github.com/containerd/nerdctl/v2/pkg/identifiers"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/stacks"
)

// GroupDeployRequest deploys a stack to every environment of a group (#104, ADR-0070).
type GroupDeployRequest struct {
	// Stack is the name of the stack on each host; it is created where it does not exist and
	// its files are replaced where it does.
	Stack string `json:"stack"`
	// Namespace on each host; empty for each environment's default namespace.
	Namespace string `json:"namespace"`
	Compose   string `json:"compose"`
	// Env replaces the .env file when set; empty keeps the hosts' .env files.
	Env string `json:"env"`
	// PrePull pulls the images on every host before any host deploys.
	PrePull bool `json:"prePull"`
	// Parallel is how many hosts are handled at once (1–10, default 1).
	Parallel int `json:"parallel"`
	// Retries of a failed step on a host (0–5).
	Retries       int  `json:"retries"`
	RemoveOrphans bool `json:"removeOrphans"`
}

// Limits of group deploys.
const (
	maxDeployParallel = 10
	maxDeployRetries  = 5
)

var (
	// deployRetryDelay is the pause before a step is tried again.
	deployRetryDelay = 10 * time.Second
	// deployPoll is how often the job of a step is checked.
	deployPoll = time.Second
	// jobUnreachable is how long the job of an unreachable agent is waited for.
	jobUnreachable = 2 * time.Minute
)

// deployGroup starts a job deploying a stack to the members of a group:
//
//	POST /api/v1/environment-groups/{id}/deploy
func (h *Handler) deployGroup(g *authz.Guard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.groupsOrFail(w) {
			return
		}
		// Deploying writes the stack's files: both permissions are needed.
		if !g.Allowed(r, authz.StacksWrite) {
			httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden, "deploying to a group needs stacks:write too")
			return
		}
		if h.Local == nil {
			httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: group deploys are not available", errdefs.ErrNotImplemented))
			return
		}
		var req GroupDeployRequest
		if !httpjson.Decode(w, r, &req) {
			return
		}
		if err := req.normalize(); err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		id, err := groupID(r)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		group, members, err := h.groupMembers(r.Context(), id)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		if len(members) == 0 {
			httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: group %q has no environments", errdefs.ErrFailedPrecondition, group.Name))
			return
		}
		s, _ := auth.SubjectFromRequest(r)
		d := &groupDeploy{groupOp: newGroupOp(h, r, req.Parallel, req.Retries), req: req}
		job, err := h.Jobs.Start(jobs.Spec{
			Values: r.Context(),
			Kind:   "group.deploy", Title: fmt.Sprintf("Deploy stack %s to group %s", req.Stack, group.Name),
			Resource: fmt.Sprintf("group/%d/stack/%s", group.ID, req.Stack),
			Action:   string(authz.StacksDeploy), User: s.Username,
		}, func(ctx context.Context, out *jobs.Output) error {
			return d.run(ctx, group.Name, members, out)
		})
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		h.log().Info("group deploy started", "group", group.Name, "stack", req.Stack, "environments", members, "user", s.Username)
		httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job, "environments": members})
	}
}

func (req *GroupDeployRequest) normalize() error {
	req.Stack = strings.TrimSpace(req.Stack)
	if err := identifiers.ValidateDockerCompat(req.Stack); err != nil {
		return fmt.Errorf("%w: stack name: %w", errdefs.ErrInvalidArgument, err)
	}
	if req.Namespace != "" {
		if err := nsids.Validate(req.Namespace); err != nil {
			return fmt.Errorf("namespace %q: %w", req.Namespace, err)
		}
	}
	if strings.TrimSpace(req.Compose) == "" {
		return fmt.Errorf("%w: the compose file is required", errdefs.ErrInvalidArgument)
	}
	if len(req.Compose) > stacks.MaxFileSize || len(req.Env) > stacks.MaxFileSize {
		return fmt.Errorf("%w: files are at most %d KiB", errdefs.ErrInvalidArgument, stacks.MaxFileSize>>10)
	}
	if req.Parallel == 0 {
		req.Parallel = 1
	}
	if req.Parallel < 1 || req.Parallel > maxDeployParallel {
		return fmt.Errorf("%w: parallel must be 1 to %d", errdefs.ErrInvalidArgument, maxDeployParallel)
	}
	if req.Retries < 0 || req.Retries > maxDeployRetries {
		return fmt.Errorf("%w: retries must be 0 to %d", errdefs.ErrInvalidArgument, maxDeployRetries)
	}
	return nil
}

// groupOp runs steps of an operation on the environments of a group (ADR-0070, ADR-0071)
// through the server's own API (Handler.Local), which forwards the requests of remote
// environments to their agents, as the user who started it.
type groupOp struct {
	h                 *Handler
	userID, user      string
	parallel, retries int
	mu                sync.Mutex
	out               io.Writer
	// local serves the calls instead of Handler.Local: a script's API, authorized by its
	// user's permissions (ADR-0082).
	local http.Handler
}

func newGroupOp(h *Handler, r *http.Request, parallel, retries int) groupOp {
	s, _ := auth.SubjectFromRequest(r)
	return groupOp{h: h, userID: strconv.FormatInt(s.UserID, 10), user: s.Username, parallel: parallel, retries: retries}
}

// groupDeploy deploys a stack to each environment (#104).
type groupDeploy struct {
	groupOp
	req GroupDeployRequest
}

func (d *groupOp) logf(env, format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = fmt.Fprintf(d.out, "\x1b[1m[%s]\x1b[0m %s\r\n", env, fmt.Sprintf(format, args...))
}

func (d *groupDeploy) run(ctx context.Context, group string, members []string, out *jobs.Output) error {
	d.out = out
	_, _ = fmt.Fprintf(out, "\x1b[1mGroup %s: %d environments (%s)\x1b[0m\r\n", group, len(members), strings.Join(members, ", "))
	failed := map[string]error{}
	var fmu sync.Mutex
	// Each phase runs on the environments that have not failed yet.
	phase := func(step func(ctx context.Context, env string) error) {
		var todo []string
		for _, env := range members {
			if failed[env] == nil {
				todo = append(todo, env)
			}
		}
		forEach(ctx, todo, d.parallel, func(env string) {
			if err := d.retry(ctx, env, step); err != nil {
				d.logf(env, "\x1b[31mfailed: %v\x1b[0m", err)
				fmu.Lock()
				failed[env] = err
				fmu.Unlock()
			}
		})
	}
	if d.req.PrePull {
		// Files and images are on every host before any host changes its containers.
		phase(func(ctx context.Context, env string) error {
			if err := d.writeStack(ctx, env); err != nil {
				return err
			}
			return d.operation(ctx, env, "pull", nil)
		})
		phase(func(ctx context.Context, env string) error {
			return d.operation(ctx, env, "up", map[string]any{"pull": true, "removeOrphans": d.req.RemoveOrphans})
		})
	} else {
		phase(func(ctx context.Context, env string) error {
			if err := d.writeStack(ctx, env); err != nil {
				return err
			}
			return d.operation(ctx, env, "up", map[string]any{"pull": true, "removeOrphans": d.req.RemoveOrphans})
		})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, env := range members {
		if err := failed[env]; err != nil {
			out.SetResult(env, "failed: "+err.Error())
		} else {
			out.SetResult(env, "deployed")
		}
	}
	ok := len(members) - len(failed)
	_, _ = fmt.Fprintf(out, "\r\n\x1b[1mDeployed to %d of %d environments\x1b[0m\r\n", ok, len(members))
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d environments failed", len(failed), len(members))
	}
	return nil
}

// forEach calls fn for each item, at most n at a time, and stops starting new ones once ctx
// is done.
func forEach(ctx context.Context, items []string, n int, fn func(string)) {
	// A fixed capacity, with the slots beyond n taken up front.
	sem := make(chan struct{}, maxDeployParallel)
	for range maxDeployParallel - min(max(n, 1), maxDeployParallel) {
		sem <- struct{}{}
	}
	var wg sync.WaitGroup
	for _, it := range items {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return
		}
		wg.Go(func() {
			defer func() { <-sem }()
			fn(it)
		})
	}
	wg.Wait()
}

// errPermanent marks errors a retry cannot fix (invalid content, missing permissions).
type errPermanent struct{ error }

func (e errPermanent) Unwrap() error { return e.error }

func (d *groupOp) retry(ctx context.Context, env string, step func(context.Context, string) error) error {
	var err error
	for attempt := 0; attempt <= d.retries; attempt++ {
		if attempt > 0 {
			d.logf(env, "%v; trying again in %s (%d of %d)", err, deployRetryDelay, attempt, d.retries)
			select {
			case <-time.After(deployRetryDelay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err = step(ctx, env); err == nil {
			return nil
		}
		var p errPermanent
		if errors.As(err, &p) || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// call sends a request to the server's own API as the user who started the deploy.
func (d *groupOp) call(ctx context.Context, method, path string, body any, v any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	// A fresh routing context: ctx may be a request's, routed already by chi.
	ctx = context.WithValue(ctx, chi.RouteCtxKey, nil)
	r, err := http.NewRequestWithContext(ctx, method, path, rd)
	if err != nil {
		return 0, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set(agent.HeaderUser, d.user)
	r.Header.Set(agent.HeaderUserID, d.userID)
	rec := httptest.NewRecorder()
	local := d.h.Local
	if d.local != nil {
		local = d.local
	}
	local.ServeHTTP(rec, r)
	if rec.Code >= 300 {
		var e httpjson.ErrorBody
		msg := strings.TrimSpace(rec.Body.String())
		if json.Unmarshal(rec.Body.Bytes(), &e) == nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		if msg == "" {
			msg = http.StatusText(rec.Code)
		}
		err := fmt.Errorf("%s", msg)
		switch rec.Code {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusUnauthorized, http.StatusUnprocessableEntity:
			return rec.Code, errPermanent{err}
		}
		return rec.Code, err
	}
	if v != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
			return rec.Code, fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}
	return rec.Code, nil
}

func (d *groupDeploy) stackPath(env, suffix string) string {
	p := "/api/v1/environments/" + url.PathEscape(env) + "/stacks"
	if suffix != "" {
		p += "/" + url.PathEscape(d.req.Stack) + "/" + suffix
	}
	if d.req.Namespace != "" {
		p += "?namespace=" + url.QueryEscape(d.req.Namespace)
	}
	return p
}

// writeStack creates the stack on a host, or replaces its compose file (and .env file when
// given).
func (d *groupDeploy) writeStack(ctx context.Context, env string) error {
	var file stacks.StackFile
	code, err := d.call(ctx, http.MethodGet, d.stackPath(env, "files/compose"), nil, &file)
	switch {
	case code == http.StatusNotFound:
		d.logf(env, "creating stack %s", d.req.Stack)
		_, err := d.call(ctx, http.MethodPost, d.stackPath(env, ""), map[string]string{
			"name": d.req.Stack, "compose": d.req.Compose, "env": d.req.Env,
		}, nil)
		return err
	case err != nil:
		return err
	}
	d.logf(env, "updating stack %s", d.req.Stack)
	if file.Content != d.req.Compose {
		if _, err := d.call(ctx, http.MethodPut, d.stackPath(env, "files/compose"),
			map[string]string{"content": d.req.Compose, "version": file.Version}, nil); err != nil {
			return err
		}
	}
	if d.req.Env == "" {
		return nil
	}
	var envFile stacks.StackFile
	if code, err := d.call(ctx, http.MethodGet, d.stackPath(env, "files/env"), nil, &envFile); err != nil && code != http.StatusNotFound {
		return err
	}
	if envFile.Content == d.req.Env {
		return nil
	}
	_, err = d.call(ctx, http.MethodPut, d.stackPath(env, "files/env"),
		map[string]string{"content": d.req.Env, "version": envFile.Version}, nil)
	return err
}

// operation runs a stack operation on a host and waits for its job.
func (d *groupDeploy) operation(ctx context.Context, env, op string, body map[string]any) error {
	var started struct {
		Job jobs.Job `json:"job"`
	}
	if body == nil {
		body = map[string]any{}
	}
	if _, err := d.call(ctx, http.MethodPost, d.stackPath(env, op), body, &started); err != nil {
		return err
	}
	verb := map[string]string{"pull": "pulling images", "up": "deploying"}[op]
	d.logf(env, "%s (job %s)", verb, started.Job.ID)
	j, err := d.waitJob(ctx, env, started.Job.ID)
	if err != nil {
		return err
	}
	if j.Status != jobs.StatusSucceeded {
		if j.Error == "" {
			j.Error = j.Status
		}
		return fmt.Errorf("%s: %s", verb, j.Error)
	}
	if op == "up" {
		d.logf(env, "\x1b[32mdeployed\x1b[0m")
	}
	return nil
}

// waitJob waits for a job of an environment: the server's own, or its agent's. An agent may
// reconnect meanwhile and keeps its jobs; the wait ends when the job is unknown or the agent
// stays unreachable for jobUnreachable.
func (d *groupOp) waitJob(ctx context.Context, env, id string) (jobs.Job, error) {
	e, _ := d.h.Envs.Get(env)
	local := e != nil && e.Kind != environment.KindAgent
	lastSeen := time.Now()
	for {
		var j jobs.Job
		var err error
		if local {
			var ok bool
			if j, ok = d.h.Jobs.Get(id); !ok {
				return j, fmt.Errorf("job %s is gone", id)
			}
		} else {
			var aj AgentJob
			err = d.h.agentGet(ctx, env, "/api/v1/agent/jobs/"+id, &aj)
			j = aj.Job
		}
		switch {
		case err == nil && j.Done():
			return j, nil
		case err == nil:
			lastSeen = time.Now()
		case ctx.Err() == nil && (strings.Contains(err.Error(), "404") || time.Since(lastSeen) > jobUnreachable):
			return j, fmt.Errorf("job %s: %w", id, err)
		}
		select {
		case <-time.After(deployPoll):
		case <-ctx.Done():
			return j, ctx.Err()
		}
	}
}

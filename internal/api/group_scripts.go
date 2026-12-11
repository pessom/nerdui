// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/envgroups"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/scheduler"
)

// GroupScriptRequest runs a script on every environment of a group once (#105, ADR-0071).
type GroupScriptRequest struct {
	HostScriptRequest
	// Parallel is how many hosts run it at once (1–10, default 10).
	Parallel int `json:"parallel"`
}

// GroupScheduleResult is the outcome of creating a schedule on one environment of a group.
type GroupScheduleResult struct {
	Environment string          `json:"environment"`
	Schedule    json.RawMessage `json:"schedule,omitempty"`
	Error       string          `json:"error,omitempty"`
}

// maxGroupOutput is how much of each host's output a group script job shows.
const maxGroupOutput = 16 << 10

// groupTarget resolves the group of the request and its members, answering errors itself.
func (h *Handler) groupTarget(w http.ResponseWriter, r *http.Request) (envgroups.Group, []string, bool) {
	if !h.groupsOrFail(w) {
		return envgroups.Group{}, nil, false
	}
	if h.Local == nil {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: group operations are not available", errdefs.ErrNotImplemented))
		return envgroups.Group{}, nil, false
	}
	id, err := groupID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return envgroups.Group{}, nil, false
	}
	group, members, err := h.groupMembers(r.Context(), id)
	if err == nil && len(members) == 0 {
		err = fmt.Errorf("%w: group %q has no environments", errdefs.ErrFailedPrecondition, group.Name)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return envgroups.Group{}, nil, false
	}
	return group, members, true
}

// runGroupScript runs a script on every member of a group as one job (#105, ADR-0071):
//
//	POST /api/v1/environment-groups/{id}/script  {"script", "timeout", "parallel"}
//
// Each host runs it as its own job, where its shell switch allows it; the group job shows
// each host's output and exit code.
func (h *Handler) runGroupScript(w http.ResponseWriter, r *http.Request) {
	var req GroupScriptRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if err := req.normalize(); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	if req.Parallel == 0 {
		req.Parallel = maxDeployParallel
	}
	if req.Parallel < 1 || req.Parallel > maxDeployParallel {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: parallel must be 1 to %d", errdefs.ErrInvalidArgument, maxDeployParallel))
		return
	}
	group, members, ok := h.groupTarget(w, r)
	if !ok {
		return
	}
	g := newGroupOp(h, r, req.Parallel, 0)
	op := &g
	job, err := h.Jobs.Start(jobs.Spec{
		Kind: "group.script", Title: "Run a script on group " + group.Name,
		Resource: fmt.Sprintf("group/%d/script", group.ID),
		Action:   string(authz.HostExec), User: op.user,
	}, func(ctx context.Context, out *jobs.Output) error {
		return op.runScript(ctx, group.Name, members, req.HostScriptRequest, out)
	})
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("group script started", "group", group.Name, "environments", members, "user", op.user)
	httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job, "environments": members})
}

func (d *groupOp) runScript(ctx context.Context, group string, members []string, req HostScriptRequest, out *jobs.Output) error {
	d.out = out
	_, _ = fmt.Fprintf(out, "\x1b[1mGroup %s: %d environments (%s)\x1b[0m\r\n", group, len(members), strings.Join(members, ", "))
	var mu sync.Mutex
	failed := 0
	forEach(ctx, members, d.parallel, func(env string) {
		result, err := d.scriptOn(ctx, env, req)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			failed++
			out.SetResult(env, "failed: "+err.Error())
			d.logf(env, "\x1b[31mfailed: %v\x1b[0m", err)
			return
		}
		out.SetResult(env, result)
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "\r\n\x1b[1mSucceeded on %d of %d environments\x1b[0m\r\n", len(members)-failed, len(members))
	if failed > 0 {
		return fmt.Errorf("%d of %d environments failed", failed, len(members))
	}
	return nil
}

// scriptOn runs the script on one environment, waits for its job and shows its output.
func (d *groupOp) scriptOn(ctx context.Context, env string, req HostScriptRequest) (string, error) {
	var started struct {
		Job jobs.Job `json:"job"`
	}
	if _, err := d.call(ctx, http.MethodPost, "/api/v1/environments/"+url.PathEscape(env)+"/host/script", req, &started); err != nil {
		return "", err
	}
	j, err := d.waitJob(ctx, env, started.Job.ID)
	if err != nil {
		return "", err
	}
	output := d.jobOutput(ctx, env, j.ID)
	if len(output) > maxGroupOutput {
		output = "…" + output[len(output)-maxGroupOutput:]
	}
	d.mu.Lock()
	_, _ = fmt.Fprintf(d.out, "\r\n\x1b[1m[%s]\x1b[0m %s\r\n%s", env, j.Status, strings.ReplaceAll(strings.TrimRight(output, "\n"), "\n", "\r\n"))
	_, _ = fmt.Fprint(d.out, "\r\n")
	d.mu.Unlock()
	if j.Status != jobs.StatusSucceeded {
		if j.Error == "" {
			j.Error = j.Status
		}
		return "", fmt.Errorf("%s", j.Error)
	}
	return "exit code 0", nil
}

// jobOutput returns the output of a job of an environment: the server's own, or its agent's.
func (d *groupOp) jobOutput(ctx context.Context, env, id string) string {
	if e, ok := d.h.Envs.Get(env); ok && e.Kind != environment.KindAgent {
		out, _ := d.h.Jobs.Output(id)
		return out
	}
	var aj AgentJob
	if err := d.h.agentGet(ctx, env, "/api/v1/agent/jobs/"+id+"?output=1", &aj); err != nil {
		return fmt.Sprintf("(the output is not available: %v)\n", err)
	}
	return aj.Output
}

// createGroupSchedules creates the same schedule on every member of a group (#105,
// ADR-0071), each kept and run by its host:
//
//	POST /api/v1/environment-groups/{id}/schedules  (a schedule without environment)
//
// It answers with the result of each environment; members that refuse it (a script on a host
// without its shell switch, a name in use) do not stop the others.
func (h *Handler) createGroupSchedules(w http.ResponseWriter, r *http.Request) {
	var in scheduler.Input
	if !httpjson.Decode(w, r, &in) {
		return
	}
	if in.Kind == scheduler.KindBackup {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: backups of nerdui are not per environment", errdefs.ErrInvalidArgument))
		return
	}
	if in.Kind == scheduler.KindHostScript && !h.scriptsAllowed(w, r) {
		return
	}
	group, members, ok := h.groupTarget(w, r)
	if !ok {
		return
	}
	op := newGroupOp(h, r, 1, 0)
	results := make([]GroupScheduleResult, 0, len(members))
	for _, env := range members {
		in.Environment = env
		var created json.RawMessage
		res := GroupScheduleResult{Environment: env}
		if _, err := op.call(r.Context(), http.MethodPost, "/api/v1/schedules?environment="+url.QueryEscape(env), in, &created); err != nil {
			res.Error = err.Error()
		} else {
			res.Schedule = created
		}
		results = append(results, res)
	}
	h.log().Info("group schedules created", "group", group.Name, "schedule", in.Name, "kind", in.Kind, "user", op.user)
	httpjson.Write(w, http.StatusOK, map[string]any{"results": results})
}

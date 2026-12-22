// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/notify"
	"github.com/pessom/nerdui/internal/procedures"
)

// Procedures (#83, ADR-0081), kept and run by the server.

// UserPermissions returns a user's name and the actions of their role now; an error when the
// user is gone or disabled.
type UserPermissions func(ctx context.Context, id int64) (string, []authz.Action, error)

func (h *Handler) procedureRoutes(r chi.Router, g *authz.Guard) {
	if h.Procedures == nil {
		return
	}
	r.Method(http.MethodGet, "/procedures", g.Protect(authz.ProceduresRead, h.listProcedures))
	r.Method(http.MethodPost, "/procedures", g.Protect(authz.ProceduresWrite, h.saveProcedure(g)))
	r.Method(http.MethodGet, "/procedures/{id}", g.Protect(authz.ProceduresRead, h.getProcedure))
	r.Method(http.MethodPut, "/procedures/{id}", g.Protect(authz.ProceduresWrite, h.saveProcedure(g)))
	r.Method(http.MethodDelete, "/procedures/{id}", g.Protect(authz.ProceduresWrite, h.deleteProcedure))
	r.Method(http.MethodPost, "/procedures/{id}/run", g.Protect(authz.ProceduresRun, h.runProcedure(g)))
}

func procedureID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: invalid procedure id", errdefs.ErrInvalidArgument)
	}
	return id, nil
}

// missingError names the permissions a user lacks for a procedure.
func missingError(who string, missing []authz.Action) error {
	names := make([]string, len(missing))
	for i, a := range missing {
		names[i] = string(a)
	}
	return fmt.Errorf("%w: %s may not %s, which the procedure's steps need", errdefs.ErrPermissionDenied, who, strings.Join(names, ", "))
}

// GET /api/v1/procedures
func (h *Handler) listProcedures(w http.ResponseWriter, r *http.Request) {
	list, err := h.Procedures.List(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"procedures": list})
}

// GET /api/v1/procedures/{id}
func (h *Handler) getProcedure(w http.ResponseWriter, r *http.Request) {
	id, err := procedureID(r)
	if err == nil {
		var p procedures.Procedure
		if p, err = h.Procedures.Get(r.Context(), id); err == nil {
			httpjson.Write(w, http.StatusOK, p)
			return
		}
	}
	httpjson.WriteErr(w, r, h.Logger, err)
}

// POST /api/v1/procedures, PUT /api/v1/procedures/{id}: the caller must be allowed every step,
// as the procedure will act as them when it runs by itself.
func (h *Handler) saveProcedure(g *authz.Guard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id int64
		if r.Method == http.MethodPut {
			var err error
			if id, err = procedureID(r); err != nil {
				httpjson.WriteErr(w, r, h.Logger, err)
				return
			}
		}
		var p procedures.Procedure
		if !httpjson.Decode(w, r, &p) {
			return
		}
		s, _ := auth.SubjectFromRequest(r)
		if missing := p.Missing(func(a authz.Action) bool { return g.Allowed(r, a) }); len(missing) > 0 {
			httpjson.WriteErr(w, r, h.Logger, missingError("you", missing))
			return
		}
		saved, err := h.Procedures.Save(r.Context(), id, p, s.UserID, s.Username)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		status := http.StatusOK
		if id == 0 {
			status = http.StatusCreated
		}
		httpjson.Write(w, status, saved)
	}
}

// DELETE /api/v1/procedures/{id}
func (h *Handler) deleteProcedure(w http.ResponseWriter, r *http.Request) {
	id, err := procedureID(r)
	if err == nil {
		err = h.Procedures.Delete(r.Context(), id)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/v1/procedures/{id}/run: runs as the caller, with the caller's permissions.
func (h *Handler) runProcedure(g *authz.Guard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := procedureID(r)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		p, err := h.Procedures.Get(r.Context(), id)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		if missing := p.Missing(func(a authz.Action) bool { return g.Allowed(r, a) }); len(missing) > 0 {
			httpjson.WriteErr(w, r, h.Logger, missingError("you", missing))
			return
		}
		s, _ := auth.SubjectFromRequest(r)
		// The caller's permissions now (role and API key), for the run's scripts.
		var perms []authz.Action
		for _, a := range authz.All() {
			if g.Allowed(r, a) {
				perms = append(perms, a)
			}
		}
		job, err := h.startProcedure(p, r.Context(), s.UserID, s.Username, s.Username, perms)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job})
	}
}

// RunProcedure runs a procedure by itself (a schedule or a webhook named by trigger) as its
// owner, with the owner's permissions now (ADR-0081).
func (h *Handler) RunProcedure(ctx context.Context, id int64, trigger string) (jobs.Job, error) {
	if h.Procedures == nil || h.Local == nil {
		return jobs.Job{}, fmt.Errorf("%w: procedures are not available", errdefs.ErrNotImplemented)
	}
	p, err := h.Procedures.Get(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	if p.OwnerID == 0 || h.UserPermissions == nil {
		return jobs.Job{}, fmt.Errorf("%w: procedure %q has no owner; save it again", errdefs.ErrFailedPrecondition, p.Name)
	}
	name, perms, err := h.UserPermissions(ctx, p.OwnerID)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("%w: the owner of procedure %q: %w", errdefs.ErrFailedPrecondition, p.Name, err)
	}
	if missing := p.Missing(func(a authz.Action) bool { return slices.Contains(perms, a) }); len(missing) > 0 {
		return jobs.Job{}, missingError("its owner "+name, missing)
	}
	values := context.Background()
	if slices.Contains(perms, authz.ContainersPrivileged) {
		values = deploypolicy.WithPrivileged(values)
	}
	return h.startProcedure(p, values, p.OwnerID, name, trigger, perms)
}

// startProcedure starts the job of a run acting as user; startedBy names who or what started it.
//
//nolint:revive // values is not the call's context: only its values are lent to the job.
func (h *Handler) startProcedure(p procedures.Procedure, values context.Context, userID int64, user, startedBy string, perms []authz.Action) (jobs.Job, error) {
	if h.Local == nil {
		return jobs.Job{}, fmt.Errorf("%w: procedures are not available", errdefs.ErrNotImplemented)
	}
	op := groupOp{h: h, userID: strconv.FormatInt(userID, 10), user: user}
	exec := &procedureExec{op: &op, allowed: func(a authz.Action) bool { return slices.Contains(perms, a) }}
	runner := &procedures.Runner{Procedure: p, Exec: exec}
	job, err := h.Jobs.Start(jobs.Spec{
		Values: values,
		Kind:   "procedure.run", Title: "Run procedure " + p.Name,
		Resource: fmt.Sprintf("procedure/%d", p.ID),
		Action:   string(authz.ProceduresRun), User: startedBy,
	}, func(ctx context.Context, out *jobs.Output) error {
		op.out = out
		err := runner.Run(ctx, out)
		status := "succeeded"
		if err != nil {
			status = "failed"
		}
		_ = h.Procedures.SetLastRun(context.WithoutCancel(ctx), p.ID, status, "")
		return err
	})
	if err != nil {
		return job, err
	}
	_ = h.Procedures.SetLastRun(context.Background(), p.ID, "running", job.ID)
	h.log().Info("procedure started", "procedure", p.Name, "as", user, "by", startedBy, "job", job.ID)
	return job, nil
}

// procedureExec does a run's work through the server's own API (Handler.Local) as its user;
// allowed are the user's permissions, for scripts (ADR-0082).
type procedureExec struct {
	op      *groupOp
	allowed func(authz.Action) bool
	mu      sync.Mutex
	script  *groupOp // made by the first script call
}

func (e *procedureExec) Members(ctx context.Context, group int64) ([]string, error) {
	_, members, err := e.op.h.groupMembers(ctx, group)
	return members, err
}

func (e *procedureExec) Call(ctx context.Context, method, path string, body, out any) error {
	_, err := e.op.call(ctx, method, path, body, out)
	return err
}

func (e *procedureExec) WaitJob(ctx context.Context, env, id string) error {
	j, err := e.op.waitJob(ctx, env, id)
	if err != nil {
		return err
	}
	if j.Status != jobs.StatusSucceeded {
		if j.Error != "" {
			return errors.New(j.Error)
		}
		return fmt.Errorf("job %s", j.Status)
	}
	return nil
}

func (e *procedureExec) Notify(_ context.Context, procedure, title, message, severity string) {
	if e.op.h.Notifier == nil {
		return
	}
	e.op.h.Notifier.Notify(notify.Event{
		Kind: notify.KindProcedure, Severity: severity, Title: title, Message: message, Object: procedure + ": " + title,
	})
}

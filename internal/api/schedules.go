// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/scheduler"
)

// Scheduled jobs (#82, ADR-0048). A schedule acts without a user at the time it runs, so
// managing schedules is an administrator's setting.
func (h *Handler) scheduleRoutes(r chi.Router, g *authz.Guard) {
	if h.Schedules == nil {
		return
	}
	// Schedules of remote environments live on their agents (ADR-0062): requests naming one
	// are forwarded, and the list without an environment includes them.
	g = g.Wrapped(h.forwardByEnvironment)
	r.Method(http.MethodGet, "/schedules", g.Protect(authz.SettingsRead, h.listSchedules))
	r.Method(http.MethodPost, "/schedules", g.Protect(authz.SettingsWrite, h.createSchedule))
	r.Method(http.MethodPut, "/schedules/{id}", g.Protect(authz.SettingsWrite, h.updateSchedule))
	r.Method(http.MethodDelete, "/schedules/{id}", g.Protect(authz.SettingsWrite, h.deleteSchedule))
	r.Method(http.MethodPost, "/schedules/{id}/run", g.Protect(authz.SettingsWrite, h.runSchedule))
	r.Method(http.MethodGet, "/schedules/{id}/runs", g.Protect(authz.SettingsRead, h.listScheduleRuns))
}

func scheduleID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: schedule %q not found", errdefs.ErrNotFound, chi.URLParam(r, "id"))
	}
	return id, nil
}

// GET /api/v1/schedules: the server's schedules and those of every online agent.
func (h *Handler) listSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := h.Schedules.List(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	items := make([]any, 0, len(list))
	for _, s := range list {
		items = append(items, s)
	}
	remote, unavailable, err := h.remoteLists(r, "/api/v1/schedules", "schedules")
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	for _, s := range remote {
		items = append(items, s)
	}
	resp := map[string]any{"schedules": items}
	if len(unavailable) > 0 {
		resp["unavailable"] = unavailable
	}
	httpjson.Write(w, http.StatusOK, resp)
}

// POST /api/v1/schedules
func (h *Handler) createSchedule(w http.ResponseWriter, r *http.Request) {
	var in scheduler.Input
	if !httpjson.Decode(w, r, &in) {
		return
	}
	if in.Kind == scheduler.KindHostScript && !h.scriptsAllowed(w, r) {
		return
	}
	v, err := h.Schedules.Create(r.Context(), in, principalName(r))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("schedule created", "schedule", v.Name, "kind", v.Kind, "cron", v.Cron, "user", principalName(r))
	httpjson.Write(w, http.StatusCreated, v)
}

// PUT /api/v1/schedules/{id}; an empty password keeps the stored one.
func (h *Handler) updateSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	var in scheduler.Input
	if !httpjson.Decode(w, r, &in) {
		return
	}
	if !h.scheduleAllowed(w, r, id, in.Kind) {
		return
	}
	v, err := h.Schedules.Update(r.Context(), id, in)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, v)
}

// DELETE /api/v1/schedules/{id}
func (h *Handler) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err == nil && !h.scheduleAllowed(w, r, id, "") {
		return
	}
	if err == nil {
		err = h.Schedules.Delete(r.Context(), id)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/v1/schedules/{id}/run starts a run now: 202 with the job.
func (h *Handler) runSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	if !h.scheduleAllowed(w, r, id, "") {
		return
	}
	job, err := h.Schedules.RunNow(r.Context(), id, principalName(r))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job})
}

// GET /api/v1/schedules/{id}/runs
func (h *Handler) listScheduleRuns(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	runs, err := h.Schedules.Runs(r.Context(), id)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"runs": runs})
}

// scriptsAllowed answers 403 unless the caller may run commands on the host: scripts on the
// host need host:exec besides settings:write (ADR-0071).
func (h *Handler) scriptsAllowed(w http.ResponseWriter, r *http.Request) bool {
	if h.mayExecOnHost(r) {
		return true
	}
	httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden, "scripts on the host need the host:exec permission")
	return false
}

// scheduleAllowed checks host:exec when the schedule id runs a script on the host, or would
// with kind. An unknown schedule is left to the handler.
func (h *Handler) scheduleAllowed(w http.ResponseWriter, r *http.Request, id int64, kind string) bool {
	cur, err := h.Schedules.Kind(r.Context(), id)
	if (err == nil && cur == scheduler.KindHostScript) || kind == scheduler.KindHostScript {
		return h.scriptsAllowed(w, r)
	}
	return true
}

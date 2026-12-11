// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/configs"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
)

// ConfigDetail is a config with the content of its files.
type ConfigDetail struct {
	configs.Config
	Content []configs.File `json:"content"`
}

// ConfigDeliverRequest delivers a config to the environments of a group.
type ConfigDeliverRequest struct {
	Group int64 `json:"group"`
	// Parallel is how many hosts are written at once (1–10, default 5).
	Parallel int `json:"parallel"`
}

// HostConfigRequest writes a config on a host.
type HostConfigRequest struct {
	Files []configs.File `json:"files"`
}

// configRoutes are the configs kept by the server (#106, ADR-0072).
func (h *Handler) configRoutes(r chi.Router, g *authz.Guard) {
	if h.Configs == nil {
		return
	}
	r.Method(http.MethodGet, "/configs", g.Protect(authz.StacksRead, h.listConfigs))
	r.Method(http.MethodPost, "/configs", g.Protect(authz.StacksWrite, h.createConfig))
	r.Method(http.MethodGet, "/configs/{id}", g.Protect(authz.StacksRead, h.getConfig))
	r.Method(http.MethodPut, "/configs/{id}", g.Protect(authz.StacksWrite, h.updateConfig))
	r.Method(http.MethodDelete, "/configs/{id}", g.Protect(authz.StacksWrite, h.deleteConfig))
	r.Method(http.MethodPost, "/configs/{id}/deliver", g.Protect(authz.StacksWrite, h.deliverConfig))
}

// hostConfigRoutes are the configs on a host, under /environments/{env}.
func (h *Handler) hostConfigRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/configs", g.Protect(authz.StacksRead, h.listHostConfigs))
	r.Method(http.MethodPut, "/configs/{name}", g.Protect(authz.StacksWrite, h.putHostConfig))
	r.Method(http.MethodDelete, "/configs/{name}", g.Protect(authz.StacksWrite, h.deleteHostConfig))
}

func configID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: config %q not found", errdefs.ErrNotFound, chi.URLParam(r, "id"))
	}
	return id, nil
}

func (h *Handler) listConfigs(w http.ResponseWriter, r *http.Request) {
	list, err := h.Configs.List(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"configs": list})
}

func (h *Handler) getConfig(w http.ResponseWriter, r *http.Request) {
	id, err := configID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	c, files, err := h.Configs.Get(r.Context(), id)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, ConfigDetail{Config: c, Content: files})
}

func (h *Handler) saveConfig(w http.ResponseWriter, r *http.Request, id int64) {
	var in configs.Input
	if !decodeLarge(w, r, &in) {
		return
	}
	c, err := h.Configs.Save(r.Context(), id, in, principalName(r))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpjson.Write(w, status, c)
}

func (h *Handler) createConfig(w http.ResponseWriter, r *http.Request) { h.saveConfig(w, r, 0) }

func (h *Handler) updateConfig(w http.ResponseWriter, r *http.Request) {
	id, err := configID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.saveConfig(w, r, id)
}

func (h *Handler) deleteConfig(w http.ResponseWriter, r *http.Request) {
	id, err := configID(r)
	if err == nil {
		err = h.Configs.Delete(r.Context(), id)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deliverConfig writes a config on every member of a group, as a job:
//
//	POST /api/v1/configs/{id}/deliver  {"group", "parallel"}
func (h *Handler) deliverConfig(w http.ResponseWriter, r *http.Request) {
	id, err := configID(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	var req ConfigDeliverRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.Parallel == 0 {
		req.Parallel = 5
	}
	if req.Parallel < 1 || req.Parallel > maxDeployParallel {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: parallel must be 1 to %d", errdefs.ErrInvalidArgument, maxDeployParallel))
		return
	}
	c, files, err := h.Configs.Get(r.Context(), id)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	if h.Groups == nil || h.Local == nil {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: groups are not available", errdefs.ErrNotImplemented))
		return
	}
	group, members, err := h.groupMembers(r.Context(), req.Group)
	if err == nil && len(members) == 0 {
		err = fmt.Errorf("%w: group %q has no environments", errdefs.ErrFailedPrecondition, group.Name)
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	g := newGroupOp(h, r, req.Parallel, 0)
	op := &g
	job, err := h.Jobs.Start(jobs.Spec{
		Kind: "config.deliver", Title: fmt.Sprintf("Deliver config %s to group %s", c.Name, group.Name),
		Resource: "config/" + c.Name,
		Action:   string(authz.StacksWrite), User: op.user,
	}, func(ctx context.Context, out *jobs.Output) error {
		return op.deliver(ctx, c.Name, files, group.Name, members, out)
	})
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("config delivery started", "config", c.Name, "group", group.Name, "environments", members, "user", op.user)
	httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job, "environments": members})
}

func (d *groupOp) deliver(ctx context.Context, name string, files []configs.File, group string, members []string, out *jobs.Output) error {
	d.out = out
	_, _ = fmt.Fprintf(out, "\x1b[1mConfig %s to group %s: %d environments (%s)\x1b[0m\r\n", name, group, len(members), strings.Join(members, ", "))
	var mu sync.Mutex
	failed := 0
	forEach(ctx, members, d.parallel, func(env string) {
		var v configs.Delivered
		_, err := d.call(ctx, http.MethodPut, "/api/v1/environments/"+url.PathEscape(env)+"/configs/"+url.PathEscape(name),
			HostConfigRequest{Files: files}, &v)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			failed++
			out.SetResult(env, "failed: "+err.Error())
			d.logf(env, "\x1b[31mfailed: %v\x1b[0m", err)
			return
		}
		out.SetResult(env, v.Path)
		d.logf(env, "\x1b[32m%d files in %s\x1b[0m", len(v.Files), v.Path)
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "\r\n\x1b[1mDelivered to %d of %d environments\x1b[0m\r\n", len(members)-failed, len(members))
	if failed > 0 {
		return fmt.Errorf("%d of %d environments failed", failed, len(members))
	}
	return nil
}

func (h *Handler) configsDirOrFail(w http.ResponseWriter, r *http.Request) bool {
	if h.ConfigsDir.Path == "" {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: configs are not available on this host", errdefs.ErrNotImplemented))
		return false
	}
	return true
}

// GET /api/v1/environments/{env}/configs: the configs delivered to the host.
func (h *Handler) listHostConfigs(w http.ResponseWriter, r *http.Request) {
	if !h.configsDirOrFail(w, r) {
		return
	}
	list, err := h.ConfigsDir.List()
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"configs": list})
}

// PUT /api/v1/environments/{env}/configs/{name}  {"files"}: writes a config on the host.
func (h *Handler) putHostConfig(w http.ResponseWriter, r *http.Request) {
	if !h.configsDirOrFail(w, r) {
		return
	}
	var req HostConfigRequest
	if !decodeLarge(w, r, &req) {
		return
	}
	v, err := h.ConfigsDir.Write(chi.URLParam(r, "name"), req.Files)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("config written", "environment", EnvFrom(r.Context()).ID, "config", v.Name, "files", len(v.Files), "user", principalName(r))
	httpjson.Write(w, http.StatusOK, v)
}

// DELETE /api/v1/environments/{env}/configs/{name}
func (h *Handler) deleteHostConfig(w http.ResponseWriter, r *http.Request) {
	if !h.configsDirOrFail(w, r) {
		return
	}
	if err := h.ConfigsDir.Remove(chi.URLParam(r, "name")); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// configBodyLimit fits the files of a config, base64-encoded in JSON.
const configBodyLimit = 2 * configs.MaxTotalSize

func decodeLarge(w http.ResponseWriter, r *http.Request, v any) bool {
	return httpjson.DecodeLimit(w, r, v, configBodyLimit)
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/httpjson"
)

// Global lists with per-environment items (ADR-0062): schedules, variables and backup targets
// keep their global endpoints, and the items of a remote environment live on its agent. The
// environment of a request is the `environment` query parameter or, for a JSON body, its
// `environment` field.

// maxEnvironmentPeek bounds the JSON body read to find its environment.
const maxEnvironmentPeek = 1 << 20

// Unavailable is an environment whose items could not be listed.
type Unavailable struct {
	Environment string `json:"environment"`
	Error       string `json:"error"`
}

// forwardByEnvironment sends a request about the items of a remote environment to its agent,
// once the server has authorized it; other requests are served here. On the agent the
// environment is its own, so the request is served locally.
func (h *Handler) forwardByEnvironment(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, fromBody, err := requestEnvironment(r)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		if id == "" {
			next.ServeHTTP(w, r)
			return
		}
		if _, ok := h.Envs.Get(id); ok {
			next.ServeHTTP(w, r)
			return
		}
		e, ok, err := h.lookupRemote(r.Context(), id)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		if !ok {
			if fromBody {
				next.ServeHTTP(w, r) // its validation reports the unknown environment
				return
			}
			httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: environment %q not found", errdefs.ErrNotFound, id))
			return
		}
		h.forwardTo(w, r, e)
	})
}

// requestEnvironment returns the environment named by the query or (fromBody) the JSON body,
// which it leaves readable for the handler.
func requestEnvironment(r *http.Request) (id string, fromBody bool, err error) {
	if id := r.URL.Query().Get("environment"); id != "" {
		return id, false, nil
	}
	if r.Body == nil || (r.Method != http.MethodPost && r.Method != http.MethodPut) {
		return "", false, nil
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		return "", false, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxEnvironmentPeek+1))
	if err != nil {
		return "", false, err
	}
	_ = r.Body.Close()
	if len(body) > maxEnvironmentPeek {
		return "", false, fmt.Errorf("%w: request body too large", errdefs.ErrInvalidArgument)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var v struct {
		Environment string `json:"environment"`
	}
	// A malformed body is reported by the handler's own decoding.
	_ = json.Unmarshal(body, &v)
	return v.Environment, true, nil
}

// forwardTo sends the request to the agent of e, or explains why it cannot.
func (h *Handler) forwardTo(w http.ResponseWriter, r *http.Request, e *environment.Environment) {
	if h.Agents == nil {
		httpjson.WriteError(w, http.StatusServiceUnavailable, httpjson.CodeUnavailable, "remote environments are disabled")
		return
	}
	st := h.Agents.Status(e.ID)
	if st.Online && !st.Compatible {
		httpjson.WriteError(w, http.StatusServiceUnavailable, httpjson.CodeUnavailable,
			fmt.Sprintf("environment %q: the agent runs nerdui %s, the server %s; upgrade the agent", e.ID, st.Version, h.Agents.Version))
		return
	}
	s, _ := auth.SubjectFromRequest(r)
	h.setHostExec(r)
	h.Agents.Forward(w, r, e.ID, strconv.FormatInt(s.UserID, 10), s.Username)
}

// remoteLists collects the list at path from every remote environment's agent. key is the
// list's field in the response, e.g. "schedules". Environments whose agent is offline,
// incompatible or fails are reported as unavailable.
func (h *Handler) remoteLists(r *http.Request, path, key string) ([]json.RawMessage, []Unavailable, error) {
	// A list asked for one environment has only its items.
	if h.Agents == nil || h.EnvStore == nil || r.URL.Query().Get("environment") != "" {
		return nil, nil, nil
	}
	envs, err := h.EnvStore.ListEnvironments(r.Context())
	if err != nil {
		return nil, nil, err
	}
	var items []json.RawMessage
	var unavailable []Unavailable
	for _, e := range envs {
		info := h.agentInfo(e)
		switch {
		case !info.Enrolled:
			continue // nothing can be there yet
		case !info.Online:
			unavailable = append(unavailable, Unavailable{e.ID, "the agent is not connected"})
			continue
		case !info.Compatible:
			unavailable = append(unavailable, Unavailable{e.ID, fmt.Sprintf("the agent runs nerdui %s: upgrade it", info.Version)})
			continue
		}
		var list map[string][]json.RawMessage
		if err := h.agentGet(r.Context(), e.ID, path, &list); err != nil {
			h.log().Warn("list items of agent", "environment", e.ID, "path", path, "error", err)
			unavailable = append(unavailable, Unavailable{e.ID, err.Error()})
			continue
		}
		for _, item := range list[key] {
			items = append(items, withEnvironment(item, e.ID))
		}
	}
	return items, unavailable, nil
}

// withEnvironment sets an agent's item's environment when it has none (e.g. a schedule that
// backs up the agent's settings), so that requests about it reach the agent.
func withEnvironment(item json.RawMessage, env string) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(item, &m) != nil {
		return item
	}
	if v, _ := m["environment"].(string); v != "" {
		return item
	}
	m["environment"] = env
	out, err := json.Marshal(m)
	if err != nil {
		return item
	}
	return out
}

// ForwardHook sends a call of an incoming webhook to the agent that issued its token: an
// agent's tokens start with its environment ID and a dot (ADR-0062). The agent checks the
// token; the server only routes the call. Other tokens are served here.
func (h *Handler) ForwardHook(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		env, _, ok := strings.Cut(chi.URLParam(r, "token"), ".")
		if !ok || h.Agents == nil || agent.ValidID(env) != nil {
			next(w, r)
			return
		}
		e, found, err := h.lookupRemote(r.Context(), env)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		if !found {
			httpjson.WriteError(w, http.StatusNotFound, httpjson.CodeNotFound, "unknown webhook")
			return
		}
		if !h.Agents.Status(e.ID).Online {
			httpjson.WriteError(w, http.StatusServiceUnavailable, httpjson.CodeUnavailable, "the host of this webhook is offline")
			return
		}
		h.setHostExec(r)
		h.Agents.Forward(w, r, e.ID, "", "")
	}
}

// setHostExec tells the agent whether the caller may run commands on the host, replacing what
// the client sent.
func (h *Handler) setHostExec(r *http.Request) {
	r.Header.Del(agent.HeaderHostExec)
	if h.mayExecOnHost(r) {
		r.Header.Set(agent.HeaderHostExec, "1")
	}
	// Whether the caller may deploy options that give power over the host (ADR-0078).
	r.Header.Del(agent.HeaderPrivileged)
	if deploypolicy.Privileged(r.Context()) {
		r.Header.Set(agent.HeaderPrivileged, "1")
	}
}

// mayExecOnHost reports whether the caller has host:exec (see Handler.HostExecAllowed).
func (h *Handler) mayExecOnHost(r *http.Request) bool {
	if allow, ok := scriptScope(r.Context()); ok {
		return allow(authz.HostExec)
	}
	return h.HostExecAllowed != nil && h.HostExecAllowed(r)
}

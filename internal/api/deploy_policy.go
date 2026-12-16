// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"sort"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/httpjson"
)

// Deploy policies (#95, ADR-0077): the images that may be deployed, for every environment and
// per environment. The server keeps them and hands each agent the policy of its environment.

// DeployPolicyPath is where the server hands an agent its policy.
const DeployPolicyPath = "/api/v1/agent/deploy-policy"

// DeployPolicy is the global policy and the environments that override it.
type DeployPolicy struct {
	Global       deploypolicy.Global       `json:"global"`
	Environments []EnvironmentDeployPolicy `json:"environments"`
}

// EnvironmentDeployPolicy is an environment's own policy.
type EnvironmentDeployPolicy struct {
	Environment string `json:"environment"`
	deploypolicy.Override
}

func (h *Handler) deployPolicyRoutes(r chi.Router, g *authz.Guard) {
	if h.Policies == nil || h.Policies.Agent {
		return
	}
	r.Method(http.MethodGet, "/deploy-policy", g.Protect(authz.SettingsRead, h.getDeployPolicy))
	r.Method(http.MethodPut, "/deploy-policy", g.Protect(authz.SettingsWrite, h.putDeployPolicy))
	r.Method(http.MethodGet, "/deploy-policy/environments/{env}", g.Protect(authz.SettingsRead, h.getEnvironmentDeployPolicy))
	r.Method(http.MethodPut, "/deploy-policy/environments/{env}", g.Protect(authz.SettingsWrite, h.putEnvironmentDeployPolicy))
	r.Method(http.MethodDelete, "/deploy-policy/environments/{env}", g.Protect(authz.SettingsWrite, h.deleteEnvironmentDeployPolicy))
}

// policyEnvironments lists every environment the server knows: local ones and enrolled agents.
func (h *Handler) policyEnvironments(ctx context.Context) ([]string, error) {
	var out []string
	for _, e := range h.Envs.List() {
		if e.Kind != environment.KindAgent {
			out = append(out, e.ID)
		}
	}
	if h.EnvStore != nil {
		stored, err := h.EnvStore.ListEnvironments(ctx)
		if err != nil {
			return nil, err
		}
		for _, e := range stored {
			out = append(out, e.ID)
		}
	}
	sort.Strings(out)
	return out, nil
}

// knownPolicyEnvironment reports whether env names an environment, writing 404 when not.
func (h *Handler) knownPolicyEnvironment(w http.ResponseWriter, r *http.Request) (string, bool) {
	env := chi.URLParam(r, "env")
	envs, err := h.policyEnvironments(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return "", false
	}
	for _, e := range envs {
		if e == env {
			return env, true
		}
	}
	httpjson.WriteError(w, http.StatusNotFound, httpjson.CodeNotFound, "unknown environment")
	return "", false
}

// GET /api/v1/deploy-policy
func (h *Handler) getDeployPolicy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	g, err := h.Policies.Global(ctx)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	envs, err := h.policyEnvironments(ctx)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	out := DeployPolicy{Global: g, Environments: []EnvironmentDeployPolicy{}}
	for _, env := range envs {
		o, ok, err := h.Policies.Override(ctx, env)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		if ok {
			out.Environments = append(out.Environments, EnvironmentDeployPolicy{Environment: env, Override: o})
		}
	}
	httpjson.Write(w, http.StatusOK, out)
}

// PUT /api/v1/deploy-policy  {"allowedImages"}
func (h *Handler) putDeployPolicy(w http.ResponseWriter, r *http.Request) {
	var in deploypolicy.Global
	if !httpjson.Decode(w, r, &in) {
		return
	}
	g, err := h.Policies.SetGlobal(r.Context(), in)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.pushDeployPolicies(r.Context())
	httpjson.Write(w, http.StatusOK, g)
}

// GET /api/v1/deploy-policy/environments/{env}: the policy that applies there.
func (h *Handler) getEnvironmentDeployPolicy(w http.ResponseWriter, r *http.Request) {
	env, ok := h.knownPolicyEnvironment(w, r)
	if !ok {
		return
	}
	e, err := h.Policies.Effective(r.Context(), env)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, e)
}

// PUT /api/v1/deploy-policy/environments/{env}  {"allowedImages"}
func (h *Handler) putEnvironmentDeployPolicy(w http.ResponseWriter, r *http.Request) {
	env, ok := h.knownPolicyEnvironment(w, r)
	if !ok {
		return
	}
	var in deploypolicy.Override
	if !httpjson.Decode(w, r, &in) {
		return
	}
	o, err := h.Policies.SetOverride(r.Context(), env, in)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.pushDeployPolicy(r.Context(), env)
	httpjson.Write(w, http.StatusOK, EnvironmentDeployPolicy{Environment: env, Override: o})
}

// DELETE /api/v1/deploy-policy/environments/{env}: follow the global policy again.
func (h *Handler) deleteEnvironmentDeployPolicy(w http.ResponseWriter, r *http.Request) {
	env, ok := h.knownPolicyEnvironment(w, r)
	if !ok {
		return
	}
	if err := h.Policies.DeleteOverride(r.Context(), env); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.pushDeployPolicy(r.Context(), env)
	w.WriteHeader(http.StatusNoContent)
}

// pushDeployPolicies hands every connected agent its policy, in the background.
func (h *Handler) pushDeployPolicies(ctx context.Context) {
	if h.Agents == nil {
		return
	}
	for _, env := range h.Agents.Online() {
		h.pushDeployPolicy(ctx, env)
	}
}

// pushDeployPolicy hands a connected agent the policy of its environment, in the background.
// An offline agent gets it when it connects (PushDeployPolicy); until then it keeps the last
// one it got.
func (h *Handler) pushDeployPolicy(ctx context.Context, env string) {
	if h.Agents == nil || !h.Agents.Status(env).Online {
		return
	}
	go h.PushDeployPolicy(context.WithoutCancel(ctx), env)
}

// PushDeployPolicy hands the agent of env the policy of its environment; the hub calls it when
// the agent connects.
func (h *Handler) PushDeployPolicy(ctx context.Context, env string) {
	if h.Policies == nil || h.Agents == nil {
		return
	}
	e, err := h.Policies.Effective(ctx, env)
	if err == nil {
		err = h.Agents.Call(ctx, env, DeployPolicyPath, e, nil)
	}
	if err != nil {
		h.log().Warn("handing the deploy policy to the agent failed; it keeps the previous one", "environment", env, "error", err)
	}
}

// receiveDeployPolicy stores the policy the server hands this agent.
func (h *Handler) receiveDeployPolicy(w http.ResponseWriter, r *http.Request) {
	var e deploypolicy.Effective
	if !httpjson.Decode(w, r, &e) {
		return
	}
	if err := h.Policies.Receive(r.Context(), e); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]bool{"ok": true})
}

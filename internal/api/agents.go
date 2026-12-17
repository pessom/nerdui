// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/store/db"
)

// EnvironmentStore keeps the remote environments (#69, ADR-0062).
type EnvironmentStore interface {
	ListEnvironments(ctx context.Context) ([]db.Environment, error)
	GetEnvironment(ctx context.Context, id string) (db.Environment, error)
	CreateEnvironment(ctx context.Context, arg db.CreateEnvironmentParams) (db.Environment, error)
	UpdateEnvironment(ctx context.Context, arg db.UpdateEnvironmentParams) (db.Environment, error)
	SetEnvironmentEnrolToken(ctx context.Context, arg db.SetEnvironmentEnrolTokenParams) (int64, error)
	DeleteEnvironment(ctx context.Context, id string) (int64, error)
}

// AgentInfo describes the agent of a remote environment.
type AgentInfo struct {
	// Enrolled is true once an agent joined with the enrolment token.
	Enrolled bool `json:"enrolled"`
	Online   bool `json:"online"`
	// Compatible is false while a connected agent runs another nerdui major.minor.
	Compatible bool       `json:"compatible"`
	Version    string     `json:"version,omitempty"`
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
	// KeyRotatedAt is when the agent's key was last set (ADR-0073).
	KeyRotatedAt *time.Time `json:"keyRotatedAt,omitempty"`
}

// AgentKeys rotates the key of this agent (agent mode, ADR-0073).
type AgentKeys interface {
	Prepare() ([]byte, error)
	Commit(pub []byte) error
}

// Enrolment is the one-time token for `nerdui agent join`, shown once.
type Enrolment struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Fingerprint is the SHA-256 of the server's self-signed certificate, which the agent
	// pins; empty when the certificate is signed by a CA or TLS is terminated by a proxy.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// EnvironmentRequest creates or changes a remote environment.
type EnvironmentRequest struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	DefaultNamespace string `json:"defaultNamespace"`
}

// remote reports whether e is served by an agent.
func remote(e *environment.Environment) bool { return e != nil && e.Kind == environment.KindAgent }

// remoteEnv returns a stored environment as a registry entry without a runtime: its
// requests are forwarded to the agent.
func remoteEnv(e db.Environment) *environment.Environment {
	return &environment.Environment{ID: e.ID, Name: e.Name, Kind: environment.KindAgent, DefaultNamespace: e.DefaultNamespace}
}

func (h *Handler) agentInfo(e db.Environment) *AgentInfo {
	info := &AgentInfo{Enrolled: len(e.PublicKey) > 0, Version: e.AgentVersion}
	if e.LastSeenAt > 0 {
		t := time.Unix(e.LastSeenAt, 0).UTC()
		info.LastSeenAt = &t
	}
	if e.KeyRotatedAt > 0 {
		t := time.Unix(e.KeyRotatedAt, 0).UTC()
		info.KeyRotatedAt = &t
	}
	if h.Agents != nil {
		st := h.Agents.Status(e.ID)
		info.Online, info.Compatible = st.Online, st.Compatible
		if st.Online {
			info.Version = st.Version
		}
	}
	return info
}

// forwardRemote sends authorized requests of remote environments to their agents.
func (h *Handler) forwardRemote(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := EnvFrom(r.Context())
		if !remote(e) {
			next.ServeHTTP(w, r)
			return
		}
		h.forwardTo(w, r, e)
	})
}

// environmentRoutes manage remote environments; the server handles them itself.
func (h *Handler) environmentRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodPost, "/environments", g.Protect(authz.EnvironmentsWrite, h.createEnvironment))
}

// environmentSelfRoutes are the routes of /environments/{env} answered by the server.
func (h *Handler) environmentSelfRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/", g.Protect(authz.SystemRead, h.get))
	r.Method(http.MethodPatch, "/", g.Protect(authz.EnvironmentsWrite, h.updateEnvironment))
	r.Method(http.MethodDelete, "/", g.Protect(authz.EnvironmentsWrite, h.deleteEnvironment))
	r.Method(http.MethodPost, "/enrolment", g.Protect(authz.EnvironmentsWrite, h.newEnrolment))
	r.Method(http.MethodPut, "/tags", g.Protect(authz.EnvironmentsWrite, h.putEnvironmentTags))
	r.Method(http.MethodPost, "/agent-key", g.Protect(authz.EnvironmentsWrite, h.rotateAgentKey))
}

// rotateAgentKey replaces the key of a connected agent (ADR-0073):
//
//	POST /api/v1/environments/{env}/agent-key
func (h *Handler) rotateAgentKey(w http.ResponseWriter, r *http.Request) {
	e, ok := h.storedEnv(w, r)
	if !ok {
		return
	}
	if h.Agents == nil || !h.Agents.Status(e.ID).Online {
		httpjson.WriteError(w, http.StatusConflict, httpjson.CodeConflict, "the agent is not connected: its key can be rotated while it is online")
		return
	}
	if err := h.Agents.RotateKey(r.Context(), e.ID); err != nil {
		httpjson.WriteError(w, http.StatusBadGateway, httpjson.CodeUnavailable, err.Error())
		return
	}
	stored, err := h.EnvStore.GetEnvironment(r.Context(), e.ID)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, h.remoteAPI(stored))
}

func (h *Handler) envStoreOrFail(w http.ResponseWriter) bool {
	if h.EnvStore == nil {
		httpjson.WriteError(w, http.StatusNotImplemented, httpjson.CodeUnavailable, "remote environments are disabled")
		return false
	}
	return true
}

func (h *Handler) enrolment() (Enrolment, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Enrolment{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	en := Enrolment{Token: token, ExpiresAt: h.now().Add(agent.EnrolTTL).UTC().Truncate(time.Second)}
	if h.Fingerprint != nil {
		en.Fingerprint = h.Fingerprint()
	}
	return en, agent.HashToken(token), nil
}

func (h *Handler) now() time.Time { return time.Now() }

func decodeEnvironment(w http.ResponseWriter, r *http.Request) (EnvironmentRequest, bool) {
	var req EnvironmentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "invalid request body")
		return req, false
	}
	req.Name = strings.TrimSpace(req.Name)
	req.DefaultNamespace = strings.TrimSpace(req.DefaultNamespace)
	if req.DefaultNamespace == "" {
		req.DefaultNamespace = "default"
	}
	if req.Name == "" || len(req.Name) > 100 {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "name is required (at most 100 characters)")
		return req, false
	}
	return req, true
}

func (h *Handler) createEnvironment(w http.ResponseWriter, r *http.Request) {
	if !h.envStoreOrFail(w) {
		return
	}
	req, ok := decodeEnvironment(w, r)
	if !ok {
		return
	}
	if err := agent.ValidID(req.ID); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, err.Error())
		return
	}
	ctx := r.Context()
	if _, exists := h.Envs.Get(req.ID); exists {
		httpjson.WriteError(w, http.StatusConflict, httpjson.CodeConflict, fmt.Sprintf("environment %q already exists", req.ID))
		return
	}
	en, hash, err := h.enrolment()
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	s, _ := auth.SubjectFromRequest(r)
	e, err := h.EnvStore.CreateEnvironment(ctx, db.CreateEnvironmentParams{
		ID: req.ID, Name: req.Name, DefaultNamespace: req.DefaultNamespace,
		EnrolTokenHash: hash, EnrolExpiresAt: en.ExpiresAt.Unix(), CreatedBy: s.Username, Now: h.now().Unix(),
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			httpjson.WriteError(w, http.StatusConflict, httpjson.CodeConflict, fmt.Sprintf("environment %q already exists", req.ID))
			return
		}
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, map[string]any{"environment": h.remoteAPI(e), "enrolment": en})
}

// storedEnv loads the remote environment of the request, answering 400 for the local one.
func (h *Handler) storedEnv(w http.ResponseWriter, r *http.Request) (db.Environment, bool) {
	if !h.envStoreOrFail(w) {
		return db.Environment{}, false
	}
	id := EnvFrom(r.Context()).ID
	if !remote(EnvFrom(r.Context())) {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, fmt.Sprintf("environment %q is not a remote environment", id))
		return db.Environment{}, false
	}
	e, err := h.EnvStore.GetEnvironment(r.Context(), id)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return db.Environment{}, false
	}
	return e, true
}

func (h *Handler) updateEnvironment(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.storedEnv(w, r); !ok {
		return
	}
	req, ok := decodeEnvironment(w, r)
	if !ok {
		return
	}
	e, err := h.EnvStore.UpdateEnvironment(r.Context(), db.UpdateEnvironmentParams{
		ID: EnvFrom(r.Context()).ID, Name: req.Name, DefaultNamespace: req.DefaultNamespace,
	})
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, h.remoteAPI(e))
}

func (h *Handler) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	e, ok := h.storedEnv(w, r)
	if !ok {
		return
	}
	if _, err := h.EnvStore.DeleteEnvironment(r.Context(), e.ID); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	if h.Groups != nil {
		if err := h.Groups.ForgetEnvironment(r.Context(), e.ID); err != nil {
			h.Logger.Warn("forget the tags and groups of a removed environment", "environment", e.ID, "error", err)
		}
	}
	if h.Policies != nil {
		if err := h.Policies.DeleteOverride(r.Context(), e.ID); err != nil {
			h.Logger.Warn("forget the deploy policy of a removed environment", "environment", e.ID, "error", err)
		}
	}
	// Removing the environment revokes the agent's key: close its tunnel.
	if h.Agents != nil {
		h.Agents.Disconnect(e.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// newEnrolment creates a new token, e.g. when the first one expired or the agent was
// reinstalled. The enrolled key stays valid until the new token is used.
func (h *Handler) newEnrolment(w http.ResponseWriter, r *http.Request) {
	e, ok := h.storedEnv(w, r)
	if !ok {
		return
	}
	en, hash, err := h.enrolment()
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	if _, err := h.EnvStore.SetEnvironmentEnrolToken(r.Context(), db.SetEnvironmentEnrolTokenParams{
		ID: e.ID, EnrolTokenHash: hash, EnrolExpiresAt: en.ExpiresAt.Unix(),
	}); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, en)
}

func (h *Handler) remoteAPI(e db.Environment) Environment {
	out := toAPI(remoteEnv(e))
	out.Agent = h.agentInfo(e)
	return out
}

// lookupRemote finds a stored remote environment for resolveEnv.
func (h *Handler) lookupRemote(ctx context.Context, id string) (*environment.Environment, bool, error) {
	if h.EnvStore == nil {
		return nil, false, nil
	}
	e, err := h.EnvStore.GetEnvironment(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return remoteEnv(e), true, nil
}

// remoteStatus answers GET /environments/{env} for a remote environment: the agent's
// status when it is online, otherwise why it is unavailable.
func (h *Handler) remoteStatus(w http.ResponseWriter, r *http.Request, e *environment.Environment) {
	stored, err := h.EnvStore.GetEnvironment(r.Context(), e.ID)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	info := h.agentInfo(stored)
	resp := EnvironmentStatus{Environment: h.remoteAPI(stored), Status: StatusUnavailable}
	resp.Agent = info
	switch {
	case !info.Enrolled:
		resp.Error = "no agent has joined yet: run the enrolment command on the host"
	case !info.Online:
		resp.Error = "the agent is not connected"
	case !info.Compatible:
		resp.Error = fmt.Sprintf("the agent runs nerdui %s, the server %s: upgrade the agent", info.Version, h.Agents.Version)
	default:
		resp, err = h.agentStatus(r, e.ID, resp)
		if err != nil {
			resp.Status, resp.Error = StatusUnavailable, err.Error()
		}
	}
	h.statusTags(r.Context(), &resp)
	httpjson.Write(w, http.StatusOK, resp)
}

// agentStatus asks the agent for its own status and keeps the server's view of the
// environment (name, kind, agent).
func (h *Handler) agentStatus(r *http.Request, env string, base EnvironmentStatus) (EnvironmentStatus, error) {
	ctx, cancel := context.WithTimeout(r.Context(), statusTimeout+2*time.Second)
	defer cancel()
	resp, err := h.Agents.Do(ctx, env, http.MethodGet, "/api/v1/environments/"+env+"/")
	if err != nil {
		return base, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return base, fmt.Errorf("agent answered %s", resp.Status)
	}
	var st EnvironmentStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return base, err
	}
	st.Environment = base.Environment
	return st, nil
}

// AgentJob is a job of an agent with the action that started it, so the server can apply
// its visibility rule (ADR-0018) to jobs of remote environments.
type AgentJob struct {
	Job    jobs.Job `json:"job"`
	Action string   `json:"action"`
	// Output is the job's output, when asked for with ?output=1 (group operations, ADR-0071).
	Output string `json:"output,omitempty"`
}

// AgentRoutes are served only in agent mode, to the server through the tunnel.
func (h *Handler) AgentRoutes(r chi.Router, g *authz.Guard) {
	if h.AgentKeys != nil {
		r.Method(http.MethodPost, "/agent/key", g.Protect(authz.EnvironmentsWrite, func(w http.ResponseWriter, r *http.Request) {
			pub, err := h.AgentKeys.Prepare()
			if err != nil {
				httpjson.WriteErr(w, r, h.Logger, err)
				return
			}
			httpjson.Write(w, http.StatusOK, agent.PublicKeyMessage{PublicKey: pub})
		}))
		r.Method(http.MethodPost, "/agent/key/commit", g.Protect(authz.EnvironmentsWrite, func(w http.ResponseWriter, r *http.Request) {
			var k agent.PublicKeyMessage
			if !httpjson.Decode(w, r, &k) {
				return
			}
			if err := h.AgentKeys.Commit(k.PublicKey); err != nil {
				httpjson.WriteError(w, http.StatusConflict, httpjson.CodeConflict, err.Error())
				return
			}
			h.log().Info("agent key rotated")
			httpjson.Write(w, http.StatusOK, map[string]bool{"ok": true})
		}))
	}
	if h.Policies != nil && h.Policies.Agent {
		r.Method(http.MethodPost, "/agent/deploy-policy", g.Protect(authz.SettingsWrite, h.receiveDeployPolicy))
	}
	r.Method(http.MethodGet, "/agent/jobs", g.Protect(authz.JobsRead, func(w http.ResponseWriter, _ *http.Request) {
		out := []AgentJob{}
		for _, j := range h.Jobs.List() {
			out = append(out, AgentJob{Job: j, Action: j.Action})
		}
		httpjson.Write(w, http.StatusOK, map[string]any{"jobs": out})
	}))
	r.Method(http.MethodGet, "/agent/jobs/{id}", g.Protect(authz.JobsRead, func(w http.ResponseWriter, r *http.Request) {
		j, ok := h.Jobs.Get(chi.URLParam(r, "id"))
		if !ok {
			httpjson.WriteError(w, http.StatusNotFound, httpjson.CodeNotFound, "job not found")
			return
		}
		aj := AgentJob{Job: j, Action: j.Action}
		if r.URL.Query().Get("output") == "1" {
			aj.Output, _ = h.Jobs.Output(j.ID)
		}
		httpjson.Write(w, http.StatusOK, aj)
	}))
}

// agentJobs lists the jobs of every online agent.
func (h *Handler) agentJobs(ctx context.Context) []AgentJob {
	if h.Agents == nil {
		return nil
	}
	var out []AgentJob
	for _, env := range h.Agents.Online() {
		var list struct {
			Jobs []AgentJob `json:"jobs"`
		}
		if err := h.agentGet(ctx, env, "/api/v1/agent/jobs", &list); err != nil {
			h.Logger.Warn("list jobs of agent", "environment", env, "error", err)
			continue
		}
		out = append(out, list.Jobs...)
	}
	return out
}

// agentJob finds a job on the online agents; it returns the agent's environment.
func (h *Handler) agentJob(ctx context.Context, id string) (string, AgentJob, bool) {
	if h.Agents == nil {
		return "", AgentJob{}, false
	}
	for _, env := range h.Agents.Online() {
		var j AgentJob
		if err := h.agentGet(ctx, env, "/api/v1/agent/jobs/"+id, &j); err == nil {
			return env, j, true
		}
	}
	return "", AgentJob{}, false
}

func (h *Handler) agentGet(ctx context.Context, env, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := h.Agents.Do(ctx, env, http.MethodGet, path)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("agent answered %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// forwardJob sends a job request (get, stream, cancel) to the agent that runs the job, when
// the caller may see it. It reports false when no agent has the job.
func (h *Handler) forwardJob(w http.ResponseWriter, r *http.Request, g *authz.Guard) bool {
	env, j, ok := h.agentJob(r.Context(), chi.URLParam(r, "id"))
	if !ok || !g.Allowed(r, authz.Action(j.Action)) {
		return false
	}
	s, _ := auth.SubjectFromRequest(r)
	h.setHostExec(r)
	h.Agents.Forward(w, r, env, strconv.FormatInt(s.UserID, 10), s.Username)
	return true
}

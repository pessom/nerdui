// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package server implements the nerdui HTTP API and serves the web UI.
package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	apispec "github.com/pessom/nerdui/api"
	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/api"
	"github.com/pessom/nerdui/internal/audit"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/backup"
	"github.com/pessom/nerdui/internal/configs"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/envgroups"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/gitstacks"
	"github.com/pessom/nerdui/internal/hostmetrics"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/notify"
	"github.com/pessom/nerdui/internal/procedures"
	"github.com/pessom/nerdui/internal/proxy"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/scans"
	"github.com/pessom/nerdui/internal/scheduler"
	"github.com/pessom/nerdui/internal/secretstores"
	"github.com/pessom/nerdui/internal/stacks"
	"github.com/pessom/nerdui/internal/templates"
	"github.com/pessom/nerdui/internal/tlsutil"
	"github.com/pessom/nerdui/internal/variables"
	"github.com/pessom/nerdui/internal/version"
	"github.com/pessom/nerdui/internal/volbackup"
	"github.com/pessom/nerdui/internal/webhooks"
)

// Config configures the HTTP server.
type Config struct {
	// Backup is what an application backup contains (#89); nil disables backups.
	Backup *backup.Source
	// Schedules are the scheduled jobs (#82); nil disables them.
	Schedules *scheduler.Service
	// Variables are the stack variables (#35); nil disables them.
	Variables *variables.Service
	// VolumeBackups back up and restore volumes (#59); nil disables them.
	VolumeBackups *volbackup.Service
	// Templates are the stack templates (#33, #34); nil disables them.
	Templates *templates.Service
	// HostMetrics samples the host (#64); nil disables host metrics.
	HostMetrics *hostmetrics.Sampler
	// BasePath is the path prefix nerdui is served under, e.g. /nerdui, or "" (#222).
	BasePath string
	// Auth provides sessions and the authentication endpoints (required).
	Auth *auth.Service
	// Authorizer decides per-action access; defaults to the roles of Auth (ADR-0058).
	Authorizer authz.Authorizer
	// Environments are the managed containerd hosts (required).
	Environments *environment.Registry
	// UI is the compiled frontend. When nil, the UI is not served.
	UI fs.FS
	// Jobs runs long operations (#126); when nil, a manager is created (tests).
	Jobs *jobs.Manager
	// EventHistory serves recorded events (#65); nil when recording is disabled.
	EventHistory api.EventHistory
	// DisableExec turns off the web terminal (#15).
	DisableExec bool
	// HostShell turns on the shell on the host (#67, ADR-0065), and scripts on it (ADR-0071).
	HostShell bool
	// RunScript runs scripts on the host (nil: hostshell.RunScript; tests).
	RunScript func(ctx context.Context, script string, out io.Writer) (int, error)
	// Scans scans images for vulnerabilities (#48, ADR-0067); nil disables it.
	Scans *scans.Service
	// Settings stores per-environment settings (#176); nil disables them.
	Settings api.Settings
	// Stacks finds compose stacks (#24); nil disables them.
	Stacks *stacks.Service
	// GitStacks deploys stacks from Git repositories (#37); nil disables them.
	GitStacks *gitstacks.Service
	// GitAuto handles webhooks of Git stacks (#38); nil answers 501.
	GitAuto *gitstacks.Auto
	// BuildDir holds the contexts of image builds while they run (#45); empty uses the
	// system's temporary directory.
	BuildDir string
	// Webhooks are the incoming webhooks (#85, #91); nil answers 501.
	Webhooks *webhooks.Service
	// ImageUpdates checks images for newer registry digests (#53); nil disables it.
	ImageUpdates api.ImageUpdates
	// AutoUpdates is the log of automatic updates (#54); nil disables it.
	AutoUpdates api.AutoUpdates
	// TrustedProxies are reverse proxies whose X-Forwarded-* headers are honored (#112).
	TrustedProxies []netip.Prefix
	// ACME serves certificates from an ACME CA (#113); nil when not configured.
	ACME *tlsutil.ACME
	// Notifications stores notification channels and Notifier sends through them (#86); nil
	// disables them.
	Notifications api.NotificationStore
	Notifier      *notify.Service
	// Audit records and serves the audit log (#79); nil disables it.
	Audit *audit.Recorder
	// EnvStore keeps remote environments, Agents their tunnels, and Fingerprint returns the
	// certificate fingerprint for enrolment commands (#69, ADR-0062); nil disables them.
	EnvStore    api.EnvironmentStore
	Agents      *agent.Hub
	Fingerprint func() string
	// EnvGroups keeps environment tags and groups (#103, ADR-0069); nil disables them.
	EnvGroups *envgroups.Service
	// Policies are the deploy policies (ADR-0077).
	Policies *deploypolicy.Service
	// SecretStores are the external secret stores (ADR-0079).
	SecretStores *secretstores.Service
	// Procedures are the stored procedures (#83, ADR-0081); nil on agents.
	Procedures *procedures.Service
	// Configs keeps the configs of hosts (#106, ADR-0072); nil disables them. ConfigsDir is
	// where this host keeps the configs delivered to it; empty disables writing them.
	Configs    *configs.Service
	ConfigsDir string
	// Agent serves nerdui in agent mode (ADR-0062): only the API, to the server through the
	// tunnel, which has authorized every request already. Auth is not used.
	Agent bool
	// AgentKeys rotates the agent's key (agent mode, ADR-0073).
	AgentKeys api.AgentKeys
	// Background, when set, runs the server's own background work until it ends: comparing the
	// stacks repository with the hosts (#40).
	Background context.Context //nolint:containedctx // the server's lifetime
	Logger     *slog.Logger
}

// VersionResponse is returned by GET /api/v1/version. Keep in sync with api/openapi.yaml.
// Build information (including the AGPL source link) is public; runtime details are only
// returned to callers allowed to perform system:read.
type VersionResponse struct {
	Nerdui  version.Info      `json:"nerdui"`
	Runtime *runtime.Versions `json:"runtime,omitempty"`
	Error   string            `json:"error,omitempty"`
	// ACME describes ACME certificates when configured (#113).
	ACME *tlsutil.ACMEStatus `json:"acme,omitempty"`
}

// APIPrefix is the path prefix of API routes subject to the default-deny check.
const APIPrefix = "/api/"

// New returns the root HTTP handler. It panics if an API route does not declare its
// authorization (programming error caught by tests).
func New(cfg Config) http.Handler {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Agent {
		cfg.Authorizer = allowAll{}
	} else if cfg.Authorizer == nil {
		cfg.Authorizer = authz.Roles{Lookup: cfg.Auth}
	}
	if cfg.Jobs == nil {
		cfg.Jobs = jobs.NewManager()
	}

	r := chi.NewRouter()
	// Before logging and authentication, so both see the client behind a trusted proxy (#112).
	r.Use(proxy.Middleware(cfg.TrustedProxies))
	r.Use(middleware.RequestID)
	r.Use(requestLogger(cfg.Logger))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpjson.Write(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	guard := authz.NewGuard(cfg.Authorizer, auth.SubjectFromRequest, cfg.Logger)
	// Callers with containers:privileged may deploy options that give power over the host;
	// the runtime checks it, in jobs too (ADR-0078).
	guard.Grants = func(r *http.Request) context.Context {
		if guard.Allowed(r, authz.ContainersPrivileged) {
			return deploypolicy.WithPrivileged(r.Context())
		}
		return r.Context()
	}
	var auditLog api.AuditLog
	if cfg.Audit != nil {
		guard.Auditor = cfg.Audit
		auditLog = cfg.Audit
	}
	// /api/docs leads to the documentation page of the UI (#87).
	r.Method(http.MethodGet, "/api/docs", authz.Public(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cfg.BasePath+"/api-docs", http.StatusFound)
	}))
	handler := &api.Handler{
		Envs: cfg.Environments, Jobs: cfg.Jobs, EventHistory: cfg.EventHistory,
		ExecDisabled: cfg.DisableExec, HostShell: cfg.HostShell, Scans: cfg.Scans, Settings: cfg.Settings, Stacks: cfg.Stacks, GitStacks: cfg.GitStacks, Webhooks: cfg.Webhooks,
		ImageUpdates: cfg.ImageUpdates, AutoUpdates: cfg.AutoUpdates, Logger: cfg.Logger,
		Notifications: cfg.Notifications, Notifier: cfg.Notifier, Audit: auditLog,
		Backup: cfg.Backup, Schedules: cfg.Schedules, Variables: cfg.Variables,
		VolumeBackups: cfg.VolumeBackups, Templates: cfg.Templates,
		HostMetrics: cfg.HostMetrics, BuildDir: cfg.BuildDir,
		EnvStore: cfg.EnvStore, Groups: cfg.EnvGroups, Policies: cfg.Policies, SecretStores: cfg.SecretStores, RunScript: cfg.RunScript,
		Procedures: cfg.Procedures,
		Configs:    cfg.Configs, ConfigsDir: configs.Dir{Path: cfg.ConfigsDir}, AgentKeys: cfg.AgentKeys, Agents: cfg.Agents, Fingerprint: cfg.Fingerprint,
	}
	if cfg.Agent {
		// The server checked the user's permissions; it says whether they include host:exec.
		handler.HostExecAllowed = func(r *http.Request) bool { return r.Header.Get(agent.HeaderHostExec) == "1" }
		guard = authz.NewGuard(cfg.Authorizer, auth.SubjectFromRequest, cfg.Logger)
		guard.Grants = func(r *http.Request) context.Context {
			if r.Header.Get(agent.HeaderPrivileged) == "1" {
				return deploypolicy.WithPrivileged(r.Context())
			}
			return r.Context()
		}
		r.Route("/api/v1", func(r chi.Router) {
			r.Use(forwardedPrincipal)
			handler.Routes(r, guard)
			handler.AgentRoutes(r, guard)
			// Webhook calls the server forwards: the agent checks their tokens.
			r.Method(http.MethodPost, "/hooks/git/{token}", authz.Public(api.GitWebhook(cfg.GitAuto, cfg.Logger)))
			r.Method(http.MethodPost, "/hooks/{token}", authz.Public(api.IncomingWebhook(cfg.Webhooks, cfg.Logger)))
		})
		if _, err := authz.Inspect(r, APIPrefix); err != nil {
			panic(err)
		}
		return r
	}
	// Backups of the configuration of stacks to Git (#41): the server collects them from every
	// reachable environment through its API.
	if cfg.Schedules != nil && cfg.GitStacks != nil {
		git := cfg.GitStacks
		cfg.Schedules.PublishStacks = func(ctx context.Context, o scheduler.Options, now time.Time, out io.Writer) error {
			var cred *int64
			if o.CredentialID > 0 {
				cred = &o.CredentialID
			}
			opts, err := git.RepoOptions(ctx, o.RepoURL, cred)
			if err != nil {
				return err
			}
			_, _, err = handler.PublishStacks(ctx, api.StackRepo{Options: opts, Branch: o.RepoBranch, Path: o.RepoPath}, now, out)
			return err
		}
	}
	// Procedures (#83): scheduled and webhook runs act as their owner, with the owner's
	// permissions at the time.
	if cfg.Procedures != nil && cfg.Auth != nil {
		authSvc := cfg.Auth
		handler.UserPermissions = func(ctx context.Context, id int64) (string, []authz.Action, error) {
			u, err := authSvc.GetUser(ctx, id)
			if err != nil {
				return "", nil, err
			}
			if u.Disabled {
				return "", nil, fmt.Errorf("user %s is disabled", u.Username)
			}
			perms, err := authSvc.RolePermissions(ctx, u.Role)
			return u.Username, perms, err
		}
		if cfg.Schedules != nil {
			cfg.Schedules.RunProcedure = handler.RunProcedure
		}
		if cfg.Webhooks != nil {
			cfg.Webhooks.RunProcedure = handler.RunProcedure
		}
	}
	// The server's own calls of its API (group deploys, #104) are authorized already.
	local := chi.NewRouter()
	local.Route("/api/v1", func(r chi.Router) {
		r.Use(forwardedPrincipal)
		handler.Routes(r, authz.NewGuard(allowAll{}, auth.SubjectFromRequest, cfg.Logger))
	})
	handler.Local = local
	// Action scripts (#84, ADR-0082) call the API as their run's user, with its permissions.
	handler.ScriptLocal = func(allow func(authz.Action) bool) http.Handler {
		r := chi.NewRouter()
		r.Route("/api/v1", func(r chi.Router) {
			r.Use(forwardedPrincipal, func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					next.ServeHTTP(w, req.WithContext(api.WithScriptScope(req.Context(), allow)))
				})
			})
			handler.Routes(r, authz.NewGuard(allowOnly(allow), auth.SubjectFromRequest, cfg.Logger))
		})
		return r
	}
	if cfg.Background != nil {
		go handler.RunGitOps(cfg.Background)
	}
	if cfg.Agents != nil && cfg.Policies != nil {
		cfg.Agents.Connected = handler.PushDeployPolicy
	}
	handler.HostExecAllowed = func(r *http.Request) bool { return guard.Allowed(r, authz.HostExec) }
	r.Route("/api/v1", func(r chi.Router) {
		cfg.Auth.Routes(r, guard)
		r.With(cfg.Auth.OptionalSession).Method(http.MethodGet, "/version", authz.Public(versionHandler(cfg.Environments, guard, cfg.ACME)))
		// Agents enrol with a one-time token and then authenticate with their key (ADR-0062).
		if cfg.Agents != nil {
			r.Method(http.MethodPost, "/agents/enrol", authz.Public(cfg.Agents.Enrol))
			r.Method(http.MethodGet, "/agents/connect", authz.Public(cfg.Agents.Connect))
		}
		// The API specification is public, like the source code (#87).
		r.Method(http.MethodGet, "/openapi.yaml", authz.Public(specHandler("application/yaml", func() ([]byte, error) { return apispec.OpenAPIYAML, nil })))
		r.Method(http.MethodGet, "/openapi.json", authz.Public(specHandler("application/json", apispec.OpenAPIJSON)))
		// Git hosts call webhooks without a session: the secret token in the path is the
		// credential (#38, ADR-0040).
		// Calls of tokens issued by agents are forwarded to them (ADR-0062).
		r.Method(http.MethodPost, "/hooks/git/{token}", authz.Public(handler.ForwardHook(api.GitWebhook(cfg.GitAuto, cfg.Logger))))
		r.Method(http.MethodPost, "/hooks/{token}", authz.Public(handler.ForwardHook(api.IncomingWebhook(cfg.Webhooks, cfg.Logger))))
		r.Group(func(r chi.Router) {
			r.Use(cfg.Auth.RequireSession, auth.CSRF, auth.PasswordChanged, cfg.Auth.MFAEnrolled)
			handler.Routes(r, guard)
		})
	})

	// Default deny (ADR-0009): every API route must declare an action or be explicitly public.
	if _, err := authz.Inspect(r, APIPrefix); err != nil {
		panic(err)
	}

	if cfg.UI != nil {
		r.NotFound(spaHandler(cfg.UI, cfg.BasePath))
	}
	return withBasePath(cfg.BasePath, r)
}

// withBasePath serves h under base (#222, ADR-0046): requests for base/… reach h without the
// prefix, base alone redirects to base/. Requests without the prefix are served as well, for
// proxies that strip it and for local health checks.
func withBasePath(base string, h http.Handler) http.Handler {
	if base == "" {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == base:
			u := *r.URL
			u.Path, u.RawPath = base+"/", ""
			http.Redirect(w, r, u.RequestURI(), http.StatusMovedPermanently) //nolint:gosec // G710: the path is the validated base path
			return
		case strings.HasPrefix(r.URL.Path, base+"/"):
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimPrefix(r.URL.Path, base)
			if r.URL.RawPath != "" {
				r2.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, base)
			}
			h.ServeHTTP(w, r2)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// specHandler serves the embedded API specification.
func specHandler(contentType string, spec func() ([]byte, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		b, err := spec()
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, httpjson.CodeInternal, "specification unavailable")
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(b)
	}
}

func versionHandler(envs *environment.Registry, guard *authz.Guard, acmeCerts *tlsutil.ACME) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp := VersionResponse{Nerdui: version.Get()}
		local, ok := envs.Get(environment.LocalID)
		if ok && guard.Allowed(r, authz.SystemRead) {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			v, err := local.Runtime.System().Versions(ctx)
			resp.Runtime = &v
			if err != nil {
				resp.Error = err.Error()
			}
			if acmeCerts != nil {
				st := acmeCerts.Status()
				resp.ACME = &st
			}
		}
		httpjson.Write(w, http.StatusOK, resp)
	}
}

// spaHandler serves static files and falls back to index.html for client-side routes. The page
// gets <base href> with the base path, which the UI reads for its URLs (#222).
func spaHandler(ui fs.FS, base string) http.HandlerFunc {
	files := http.FileServerFS(ui)
	index, indexErr := fs.ReadFile(ui, "index.html")
	index = bytes.Replace(index, []byte(`<base href="/"`), []byte(`<base href="`+html.EscapeString(base)+`/"`), 1)
	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			httpjson.WriteError(w, http.StatusNotFound, httpjson.CodeNotFound, "not found")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if _, err := fs.Stat(ui, name); !errors.Is(err, fs.ErrNotExist) {
				files.ServeHTTP(w, r)
				return
			}
		}
		if indexErr != nil {
			http.Error(w, "web UI is not built: run `make web` and rebuild nerdui", http.StatusNotFound)
			return
		}
		serveIndex(w)
	}
}

// ContentSecurityPolicy restricts the UI to its own origin. Inline styles are allowed because
// Mantine sets style attributes; scripts are only loaded from the embedded bundle.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"

// securityHeaders sets browser security headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func requestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)
			log.LogAttrs(r.Context(), slog.LevelDebug, "http request",
				slog.String("method", r.Method),
				slog.String("path", redactPath(r.URL.Path)),
				slog.String("remote", r.RemoteAddr),
				slog.Int("status", ww.Status()),
				slog.Duration("duration", time.Since(start)),
				slog.String("request_id", middleware.GetReqID(r.Context())),
			)
		})
	}
}

// redactPath hides the secret tokens of webhook paths in logs.
func redactPath(p string) string {
	for _, hooks := range []string{"/api/v1/hooks/git/", "/api/v1/hooks/"} {
		if strings.HasPrefix(p, hooks) && len(p) > len(hooks) {
			return hooks + "<token>"
		}
	}
	return p
}

// allowOnly authorizes the actions allow allows: action scripts (ADR-0082).
type allowOnly func(authz.Action) bool

func (f allowOnly) Authorize(_ context.Context, _ authz.Subject, a authz.Action, _ authz.Resource) error {
	if !f(a) {
		return fmt.Errorf("%w: a script of this user may not %s", authz.ErrForbidden, a)
	}
	return nil
}

// allowAll authorizes everything: in agent mode the server has authorized each request.
type allowAll struct{}

func (allowAll) Authorize(context.Context, authz.Subject, authz.Action, authz.Resource) error {
	return nil
}

// forwardedPrincipal makes the user the server forwarded a request for the request's subject
// (agent mode, ADR-0062), so jobs and logs name them.
func forwardedPrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.Header.Get(agent.HeaderUserID), 10, 64)
		name := r.Header.Get(agent.HeaderUser)
		if name == "" {
			name = "nerdui"
		}
		p := auth.Principal{User: auth.User{ID: id, Username: name, Role: authz.RoleAdmin}}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

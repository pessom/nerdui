// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/api"
	"github.com/pessom/nerdui/internal/audit"
	"github.com/pessom/nerdui/internal/auth"
	"github.com/pessom/nerdui/internal/autoheal"
	"github.com/pessom/nerdui/internal/backup"
	"github.com/pessom/nerdui/internal/config"
	"github.com/pessom/nerdui/internal/configs"
	"github.com/pessom/nerdui/internal/deploypolicy"
	"github.com/pessom/nerdui/internal/envgroups"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/events"
	"github.com/pessom/nerdui/internal/gitstacks"
	"github.com/pessom/nerdui/internal/hostmetrics"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/notify"
	"github.com/pessom/nerdui/internal/privileged"
	"github.com/pessom/nerdui/internal/procedures"
	"github.com/pessom/nerdui/internal/proxy"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/scans"
	"github.com/pessom/nerdui/internal/scheduler"
	"github.com/pessom/nerdui/internal/secretbox"
	"github.com/pessom/nerdui/internal/secretstores"
	"github.com/pessom/nerdui/internal/server"
	"github.com/pessom/nerdui/internal/stacks"
	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/templates"
	"github.com/pessom/nerdui/internal/tlsutil"
	"github.com/pessom/nerdui/internal/updates"
	"github.com/pessom/nerdui/internal/variables"
	"github.com/pessom/nerdui/internal/version"
	"github.com/pessom/nerdui/internal/volbackup"
	"github.com/pessom/nerdui/internal/webhooks"
	"github.com/pessom/nerdui/web"
)

const shutdownTimeout = 15 * time.Second

// runServe validates the configuration, prepares the data directory and serves HTTP
// until ctx is canceled.
func runServe(ctx context.Context, cfg config.Config, logOut io.Writer) error {
	return serveNerdui(ctx, cfg, logOut, nil)
}

// serveNerdui serves nerdui. With an agent state it runs in agent mode (ADR-0062): no listener, TLS
// or sign-in; the API is served to the server through the tunnel, for the environment the
// agent was enrolled as.
func serveNerdui(ctx context.Context, cfg config.Config, logOut io.Writer, agentState *agent.State) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}

	logger := slog.New(slog.NewJSONHandler(logOut, &slog.HandlerOptions{Level: cfg.SlogLevel()}))
	slog.SetDefault(logger)

	// Before the data directory is created: in a container it must be the host's (#145).
	if err := checkContainer(logger, cfg, agentState != nil || !cfg.NoLocalEnvironment); err != nil {
		return err
	}

	insecure, err := cfg.EnsureDataDir()
	if err != nil {
		return err
	}
	if insecure {
		logger.Warn("data directory is accessible by group or others; restrict it with chmod 700",
			"data_dir", cfg.DataDir)
	}

	st, err := store.Open(ctx, cfg.DataDir, store.WithLogf(func(format string, args ...any) {
		logger.Info(fmt.Sprintf(format, args...))
	}))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = st.Close() }()
	schema, err := st.SchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	agentMode := agentState != nil
	var (
		ln          net.Listener
		scheme      = "http"
		acmeCerts   *tlsutil.ACME
		fingerprint string
		trusted     []netip.Prefix
	)
	if !agentMode {
		if ln, err = listen(ctx, cfg.Listen); err != nil {
			return err
		}
		closeLn := func() { _ = ln.Close() }
		if cfg.TLS {
			tlsCfg, a, fp, err := tlsConfig(cfg, logger)
			if err != nil {
				closeLn()
				return err
			}
			ln = tls.NewListener(ln, tlsCfg)
			scheme = "https"
			acmeCerts = a
			fingerprint = fp
		}
		if trusted, err = proxy.ParsePrefixes(cfg.TrustedProxies); err != nil { // validated with the config
			closeLn()
			return err
		}
		switch {
		case !cfg.TLS && len(trusted) == 0:
			logger.Warn("TLS is disabled and no --trusted-proxies are set: passwords and terminal sessions " +
				"travel unencrypted unless a reverse proxy terminates TLS; set --trusted-proxies to its address " +
				"so session cookies are marked Secure and client addresses are logged")
		case len(trusted) > 0:
			logger.Info("trusting X-Forwarded-* headers", "proxies", cfg.TrustedProxies)
		}
	}
	closeLn := func() {
		if ln != nil {
			_ = ln.Close()
		}
	}
	basePath, err := config.NormalizeBasePath(cfg.BasePath) // validated with the config
	if err != nil {
		closeLn()
		return err
	}

	// Stack variables (#35) and the single sign-on client secret (#76) are encrypted with a key
	// file next to the database.
	box, err := secretbox.LoadOrCreate(cfg.EffectiveSecretKeyFile())
	if err != nil {
		closeLn()
		return err
	}
	// The audit log (#79) records requests through the authorization guard and logins.
	auditLog := &audit.Recorder{Store: st.Write(), Retention: cfg.AuditRetention, Logger: logger}
	// An agent has no users: the server signs them in (ADR-0062).
	var authSvc *auth.Service
	if !agentMode {
		authSvc, err = auth.New(ctx, st, auth.Options{
			SecureCookie: cfg.TLS, CookiePath: basePath, Logger: logger, Audit: auditLog, Box: box,
			HTTPClient: &http.Client{Timeout: 30 * time.Second},
		})
		if err != nil {
			closeLn()
			return fmt.Errorf("init authentication: %w", err)
		}
		cleanupCtx, stopCleanup := context.WithCancel(ctx)
		defer stopCleanup()
		go authSvc.CleanupLoop(cleanupCtx)
	}

	ncfg, ncfgPath, err := runtime.LoadNerdctlConfig()
	if err != nil {
		logger.Warn("cannot read nerdctl config, using nerdctl defaults", "path", ncfgPath, "error", err)
	}
	logger.Info("nerdctl config", "path", ncfgPath, "data_root", ncfg.DataRoot)
	stackVars := &variables.Service{Store: st.Write(), Box: box}
	// What may be deployed (ADR-0077): an agent checks the policy the server handed it.
	policies := &deploypolicy.Service{Store: st.Write(), Agent: agentMode}
	// Bind mounts of nerdui's and containerd's data are dangerous too (#81).
	hostPaths := privileged.Checker{Paths: append(slices.Clone(privileged.SystemPaths), absPath(cfg.DataDir), ncfg.DataRoot)}
	var local *environment.Environment
	// External secret stores (#36, ADR-0079): the server resolves references for its hosts and
	// for agents, which ask it through their tunnel.
	var secretStores *secretstores.Service
	var outbox *agent.Outbox
	// Procedures (#83, ADR-0081) are kept and run by the server.
	var procs *procedures.Service
	if agentMode {
		outbox = &agent.Outbox{Logger: logger}
	} else {
		secretStores = &secretstores.Service{Store: st.Write(), Box: box}
		procs = &procedures.Service{Store: st}
	}
	resolveSecrets := func(ctx context.Context, vars map[string]string) (map[string]string, error) {
		if outbox != nil {
			return outbox.ResolveSecrets(ctx, vars)
		}
		return secretStores.Resolve(ctx, local.ID, vars)
	}
	rt := runtime.New(cfg.ContainerdAddress, cfg.Namespace,
		runtime.WithNerdctl(cfg.NerdctlPath, cfg.SkipNerdctlVersionCheck),
		runtime.WithNerdctlConfig(ncfg),
		runtime.WithComposeVars(stackVars.Values),
		runtime.WithGuard(policies.Guard(func() string { return local.ID }, hostPaths)),
		runtime.WithSecrets(resolveSecrets))
	local = environment.Local(rt, cfg.Namespace)
	if agentMode {
		// The agent serves its host as the environment it was enrolled as, so jobs, events and
		// paths carry the server's ID for it.
		local.ID, local.Name = agentState.Environment, agentState.Name
		if agentState.DefaultNamespace != "" {
			local.DefaultNamespace = agentState.DefaultNamespace
		}
	}
	// A server can manage remote environments only, without containerd (ADR-0062).
	noLocal := cfg.NoLocalEnvironment && !agentMode
	envs := environment.NewRegistry(local)
	if noLocal {
		_ = rt.Close()
		envs = environment.NewRegistry()
		logger.Info("no local environment: managing remote environments only")
	}
	defer func() { _ = envs.Close() }()
	// Background work (compatibility check, event hubs) does not delay startup; it is
	// canceled and awaited when serving ends, so nothing outlives runServe.
	var checks sync.WaitGroup
	checkCtx, cancelChecks := context.WithCancel(ctx)
	defer checks.Wait()
	defer cancelChecks()
	if !noLocal {
		checks.Go(func() { logRuntimeCompatibility(checkCtx, logger, rt) })
	}
	for _, env := range envs.List() {
		checks.Go(func() { env.Events.Run(checkCtx) })
		if cfg.EventsRetention > 0 {
			rec := &events.Recorder{
				Environment: env.ID, Hub: env.Events, Store: st, Names: rt.ContainerName,
				Retention: cfg.EventsRetention, Logger: logger,
			}
			checks.Go(func() { rec.Run(checkCtx) })
		}
	}

	// Notifications (#86) are sent in the background. An agent hands its events and the
	// results of its jobs to the server, which owns the channels and the audit log (ADR-0062).
	hostname, _ := os.Hostname()
	notifier := &notify.Service{Store: st.Write(), Host: hostname, Logger: logger}
	if agentMode {
		notifier.Deliver = outbox.Notify
	}
	checks.Go(func() { notifier.Run(checkCtx) })
	checks.Go(func() { auditLog.Run(checkCtx) })
	for _, env := range envs.List() {
		w := &notify.Watcher{Env: env, Notifier: notifier, Logger: logger}
		checks.Go(func() { w.Run(checkCtx) })
	}
	// Unhealthy containers are reported, and restarted when labeled (#22).
	healer := &autoheal.Healer{Environments: envs, Notify: notifier.Notify, Logger: logger}
	checks.Go(func() { healer.Run(checkCtx) })
	// Host CPU, memory, disk and network, with alert thresholds (#64). The disks watched are
	// the root filesystem and those of nerdui's, containerd's and nerdctl's data.
	// Without a local environment, the server's own host is not shown.
	var hostMetrics *hostmetrics.Sampler
	if !noLocal {
		hostMetrics = &hostmetrics.Sampler{
			Paths:       []string{"/", cfg.DataDir, "/var/lib/containerd", ncfg.DataRoot},
			Environment: envs.List()[0].ID,
			Alerts: func(ctx context.Context) (hostmetrics.Alerts, error) {
				return hostmetrics.LoadAlerts(ctx, st.Read())
			},
			Notify: notifier.Notify, Logger: logger,
		}
		checks.Go(func() { hostMetrics.Run(checkCtx) })
	}

	// Background jobs (#126) are canceled and awaited when serving ends.
	jobManager := jobs.NewManager()
	defer jobManager.Close()
	jobManager.OnFinish = func(j jobs.Job) {
		auditLog.JobFinished(j)
		if outbox != nil {
			outbox.JobFinished(j.ID, j.Status, j.Error)
		}
		// Automatic updates report their own failures.
		if j.Status == jobs.StatusFailed && j.User != updates.AutoUser {
			notifier.Notify(notify.Event{
				Kind: notify.KindJobFailed, Severity: notify.SeverityError, Environment: j.Environment,
				Namespace: j.Namespace, Title: j.Title + " failed", Message: j.Error, Object: j.ID,
			})
		}
	}
	// Git stacks (#37) are cloned into <data-dir>/git.
	gitDir := filepath.Join(cfg.DataDir, "git")
	stackService := &stacks.Service{
		Dir: cfg.EffectiveStacksDir(), Registry: st.Read(), Writer: st.Write(), ScanDirs: cfg.StacksScanDirs,
		Git: st.Read(), GitDir: gitDir,
	}
	gitStacks := &gitstacks.Service{Dir: gitDir, Store: st.Write(), Stacks: stackService}
	// Files of stacks written under a 0077 umask before #387 become readable by containers.
	for _, dir := range []string{stackService.Dir, gitDir} {
		if err := stacks.ShareAll(dir); err != nil {
			logger.Warn("stacks: make files readable by containers", "dir", dir, "error", err)
		}
	}
	gitAuto := &gitstacks.Auto{
		Service: gitStacks, Environments: envs, Jobs: jobManager, Notify: notifier.Notify, Logger: logger, Base: checkCtx,
	}
	checks.Go(func() { gitAuto.Run(checkCtx) })
	incoming := &webhooks.Service{Store: st.Write(), Environments: envs, Stacks: stackService, Jobs: jobManager}
	if agentMode {
		// The server routes webhook calls to the agent by the prefix of the token (ADR-0062).
		incoming.TokenPrefix = local.ID + "."
		gitStacks.TokenPrefix = local.ID + "."
	}
	// Vulnerability scans of images (#48, ADR-0067); archives are written next to the data.
	imageScans := &scans.Service{
		Store: st.Write(), Jobs: jobManager, TmpDir: filepath.Join(cfg.DataDir, "scans"),
		Image: cfg.ScannerImage, Logger: logger,
	}
	// Image update checks (#53) on each environment's schedule, each followed by the automatic
	// updates of opted-in containers and stacks (#54).
	autoUpdates := &updates.Updater{
		Store: st.Write(), Jobs: jobManager, Stacks: stackService, Base: checkCtx, Notify: notifier.Notify,
		Scanner: imageScans,
	}
	imageUpdates := &updates.Checker{
		Environments: envs, Store: st.Write(), Logger: logger, AfterCheck: autoUpdates.Run, Notify: notifier.Notify,
	}
	// Scheduled jobs (#82): prune, backups, restarts and redeploys, image update checks.
	backupSource := &backup.Source{
		Store: st, DataDir: cfg.DataDir, StacksDir: cfg.EffectiveStacksDir(), KeyFile: cfg.EffectiveSecretKeyFile(),
	}
	volumeBackups := &volbackup.Service{Store: st.Write(), Box: box}
	schedules := &scheduler.Service{
		HostScripts: cfg.EnableHostShell,
		Store:       st.Write(), Jobs: jobManager, Environments: envs, Actions: incoming, Backup: backupSource,
		Volumes: volumeBackups, Scans: imageScans,
		CheckImages: imageUpdates.CheckAndUpdate, Logger: logger,
	}
	volumeBackups.InUse = schedules.TargetUsers
	imageUpdates.NextCheck = func(ctx context.Context, env string) *time.Time {
		return schedules.NextOf(ctx, scheduler.KindImageUpdates, env)
	}
	var envIDs []string
	for _, e := range envs.List() {
		envIDs = append(envIDs, e.ID)
	}
	if err := schedules.MigrateImageChecks(ctx, st.Write(), envIDs, imageUpdates.Interval); err != nil {
		logger.Warn("scheduler: move image update checks to a schedule", "error", err)
	}
	checks.Go(func() { schedules.Run(checkCtx) })

	// Hijacked WebSocket connections are neither tracked nor closed by Shutdown; their
	// request contexts derive from streamsCtx, which is canceled after Shutdown so streams
	// end with "going away" (ADR-0007).
	streamsCtx, cancelStreams := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelStreams()
	// Remote environments connect through agents (#69, #70, ADR-0062); an agent has none.
	var (
		agents    *agent.Hub
		envStore  api.EnvironmentStore
		envGroups *envgroups.Service
		hostCfgs  *configs.Service
		ui        = web.Dist()
	)
	if agentMode {
		ui = nil
	} else {
		// The server proves its identity to agents with a key derived from the secret key, which
		// backups keep (ADR-0073).
		seed, err := box.Derive("nerdui agent tunnel server identity v1")
		if err != nil {
			closeLn()
			return err
		}
		agents = &agent.Hub{Store: st.Write(), Version: version.Version, Logger: logger, Identity: ed25519.NewKeyFromSeed(seed),
			ResolveSecrets: secretStores.ResolveRefs,
			Reports: func(_ string, r agent.Report) {
				for _, ev := range r.Events {
					notifier.Notify(ev)
				}
				for _, j := range r.Jobs {
					auditLog.JobFinished(jobs.Job{ID: j.ID, Status: j.Status, Error: j.Error})
				}
			}}
		envStore = st.Write()
		envGroups = &envgroups.Service{Store: st}
		hostCfgs = &configs.Service{Store: st}
	}
	var eventHistory api.EventHistory
	if cfg.EventsRetention > 0 {
		eventHistory = st.Read()
	}
	srv := &http.Server{
		Handler: server.New(server.Config{
			BasePath:      basePath,
			Backup:        backupSource,
			Schedules:     schedules,
			Variables:     stackVars,
			VolumeBackups: volumeBackups,
			Templates:     &templates.Service{Store: st.Write(), Registry: &templates.Registries{}},
			HostMetrics:   hostMetrics,
			Auth:          authSvc, Environments: envs, UI: ui, Jobs: jobManager, TrustedProxies: trusted,
			ACME:         acmeCerts,
			EventHistory: eventHistory, DisableExec: cfg.DisableExec, HostShell: cfg.EnableHostShell, Scans: imageScans, Settings: st.Write(),
			Stacks:        stackService,
			GitStacks:     gitStacks,
			BuildDir:      filepath.Join(cfg.DataDir, "builds"),
			GitAuto:       gitAuto,
			Webhooks:      incoming,
			ImageUpdates:  imageUpdates,
			AutoUpdates:   autoUpdates,
			Notifications: st.Write(), Notifier: notifier, Audit: auditLog,
			EnvStore: envStore, EnvGroups: envGroups, Policies: policies, SecretStores: secretStores, Procedures: procs, Configs: hostCfgs, ConfigsDir: filepath.Join(cfg.DataDir, "configs"), Agents: agents, Fingerprint: func() string { return fingerprint },
			Agent: agentMode,
			Background: func() context.Context {
				if agentMode {
					return nil
				}
				return ctx
			}(),
			AgentKeys: func() api.AgentKeys {
				if agentMode {
					return agent.Keys{Dir: cfg.DataDir}
				}
				return nil
			}(),
			Logger: logger,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return streamsCtx },
	}

	if agentMode {
		logger.Info("nerdui agent started",
			"server", agentState.Server, "environment", agentState.Environment,
			"containerd", cfg.ContainerdAddress, "data_dir", cfg.DataDir,
			"schema_version", schema, "version", version.Version)
		err := agent.Run(ctx, *agentState, version.Version, srv.Handler, outbox, logger)
		logger.Info("shutting down")
		cancelStreams()
		return err
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	if acmeCerts != nil {
		checks.Go(func() { acmeCerts.Warm(checkCtx, acmeRetry) })
		if cfg.TLSACMEHTTP != "" {
			httpSrv, err := acmeHTTPServer(ctx, cfg, acmeCerts)
			if err != nil {
				_ = srv.Close()
				return err
			}
			defer func() { _ = httpSrv.Close() }()
		}
	}

	logger.Info("nerdui started",
		"url", scheme+"://"+ln.Addr().String(),
		"containerd", cfg.ContainerdAddress,
		"namespace", cfg.Namespace,
		"data_dir", cfg.DataDir,
		"schema_version", schema,
		"version", version.Version)

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		err := srv.Shutdown(shutdownCtx)
		cancelStreams()
		if err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	}
}

// logRuntimeCompatibility reports the nerdctl and containerd checks at startup
// (ADR-0011, ADR-0012). It never fails startup: problems put nerdui into read-only mode or
// show warnings in the UI.
func logRuntimeCompatibility(ctx context.Context, logger *slog.Logger, rt *runtime.Client) {
	// nerdctl is checked first: it does not depend on containerd being reachable.
	st := rt.Nerdctl(ctx)
	switch {
	case st.Compatible:
		logger.Info("nerdctl compatible", "path", st.Path, "version", st.Version, "required", st.Required+".x")
	case st.CheckSkipped:
		logger.Warn("nerdctl version check skipped (--skip-nerdctl-version-check): unsupported configuration",
			"path", st.Path, "version", st.Version, "required", st.Required+".x", "error", st.Error)
	default:
		logger.Warn(api.ReadOnlyReason(st), "path", st.Path)
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v, err := rt.Versions(ctx)
	switch {
	case err != nil:
		if ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			logger.Warn("containerd is not reachable yet", "error", err)
		}
	case !v.ContainerdSupported:
		logger.Warn("unsupported containerd version: nerdui works but is not tested with it",
			"version", v.Containerd, "supported", runtime.SupportedContainerdMinors(), "nerdctl", runtime.NerdctlLibraryVersion())
	default:
		logger.Info("containerd connected", "version", v.Containerd)
	}
}

// tlsConfig prepares the certificate manager (ADR-0005) and logs what is served so users
// can compare the fingerprint with the one shown by their browser.
// acmeRetry is the pause between attempts to obtain ACME certificates at start.
const acmeRetry = 10 * time.Minute

// acmeHTTPServer answers HTTP-01 challenges and redirects to HTTPS (#113).
func acmeHTTPServer(ctx context.Context, cfg config.Config, a *tlsutil.ACME) (*http.Server, error) {
	ln, err := listen(ctx, cfg.TLSACMEHTTP)
	if err != nil {
		return nil, fmt.Errorf("--tls-acme-http: %w", err)
	}
	_, port, _ := net.SplitHostPort(cfg.Listen)
	srv := &http.Server{Handler: a.HTTPHandler(port), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return srv, nil
}

// tlsConfig also returns the fingerprint agents pin (ADR-0062): that of the self-signed
// certificate, or "" when a CA signs it.
func tlsConfig(cfg config.Config, logger *slog.Logger) (*tls.Config, *tlsutil.ACME, string, error) {
	logf := func(format string, args ...any) { logger.Info(fmt.Sprintf(format, args...)) }
	var (
		mgr *tlsutil.Manager
		err error
	)
	if cfg.TLSCert != "" {
		mgr, err = tlsutil.FromFiles(cfg.TLSCert, cfg.TLSKey, tlsutil.WithLogf(logf))
	} else {
		mgr, err = tlsutil.SelfSigned(cfg.TLSDir(), tlsutil.LocalHosts(), tlsutil.WithLogf(logf))
	}
	if err != nil {
		return nil, nil, "", err
	}
	info := mgr.Info()
	ips := make([]string, 0, len(info.IPAddresses))
	for _, ip := range info.IPAddresses {
		ips = append(ips, ip.String())
	}
	logger.Info("TLS certificate",
		"self_signed", info.SelfSigned,
		"file", info.CertFile,
		"expires", info.NotAfter.Format(time.DateOnly),
		"dns_names", info.DNSNames,
		"ip_addresses", ips,
		"sha256", info.SHA256)
	fp := ""
	if info.SelfSigned {
		fp = info.SHA256
	}
	if len(cfg.TLSACMEDomains) == 0 {
		return mgr.TLSConfig(), nil, fp, nil
	}
	dir, _ := tlsutil.ACMEDirectory(cfg.TLSACMECA) // validated with the config
	a := tlsutil.NewACME(mgr, tlsutil.ACMEOptions{
		Domains: cfg.TLSACMEDomains, Email: cfg.TLSACMEEmail, DirectoryURL: dir,
		CacheDir: filepath.Join(cfg.TLSDir(), "acme"), Logf: logf,
	})
	logger.Info("ACME certificates", "domains", cfg.TLSACMEDomains, "ca", dir, "http01", cfg.TLSACMEHTTP)
	return a.TLSConfig(), a, "", nil
}

// listen opens the TCP listener and turns common failures into actionable messages.
func listen(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	switch {
	case err == nil:
		return ln, nil
	case errors.Is(err, syscall.EADDRINUSE):
		return nil, fmt.Errorf("address %s is already in use; choose another one with --listen (or NERDUI_LISTEN)", addr)
	case errors.Is(err, syscall.EACCES):
		return nil, fmt.Errorf("permission denied to listen on %s; use a port above 1024 or run as root", addr)
	default:
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}
}

// absPath returns p as an absolute path; p itself when that fails.
func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

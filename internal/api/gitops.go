// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/gitops"
	"github.com/pessom/nerdui/internal/gitrepo"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/notify"
	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
)

// Stacks as code (#40, ADR-0076): a repository in the layout of ADR-0075 describes the stacks
// of each environment; nerdui shows how the hosts differ and applies the repository on request.

const gitopsSetting = "gitops"

// GitOpsSettings is the repository that describes the stacks.
type GitOpsSettings struct {
	RepoURL      string `json:"repoUrl"`
	Branch       string `json:"branch"`
	CredentialID int64  `json:"credentialId,omitempty"`
	Path         string `json:"path"`
	// PollInterval is how often the repository is compared, in seconds; 0 only on request.
	PollInterval int64 `json:"pollInterval"`
}

// GitOpsPlan is the result of comparing the repository with the hosts.
type GitOpsPlan struct {
	Commit    gitrepo.Commit  `json:"commit"`
	CheckedAt time.Time       `json:"checkedAt"`
	Changes   []gitops.Change `json:"changes"`
	// Unavailable are environments of the repository whose hosts could not be asked.
	Unavailable []string `json:"unavailable"`
	// Unknown are folders of the repository that name no environment.
	Unknown []string `json:"unknown"`
	// NotInRepository are reachable environments the repository does not describe: left alone.
	NotInRepository []string `json:"notInRepository"`
	Error           string   `json:"error,omitempty"`
}

// GitOpsApplyRequest applies a checked commit.
type GitOpsApplyRequest struct {
	// Commit is the commit that was checked; a newer one in the branch is refused (409).
	Commit string `json:"commit"`
	// Deploy runs compose up for created and changed stacks: where they run, or new ones in
	// the environment's default namespace.
	Deploy bool `json:"deploy"`
	// RemoveExtra deletes stacks the repository does not have.
	RemoveExtra bool `json:"removeExtra"`
}

// gitopsState keeps the last plan and the commit last announced.
type gitopsState struct {
	mu        sync.Mutex
	plan      *GitOpsPlan
	announced string
}

var pollIntervals = []int64{0, 300, 900, 3600, 6 * 3600, 24 * 3600}

func (h *Handler) gitopsRoutes(r chi.Router, g *authz.Guard) {
	if h.Settings == nil || h.GitStacks == nil || h.Local == nil {
		return
	}
	r.Method(http.MethodGet, "/gitops", g.Protect(authz.SettingsRead, h.getGitOps))
	r.Method(http.MethodPut, "/gitops", g.Protect(authz.SettingsWrite, h.putGitOps))
	r.Method(http.MethodPost, "/gitops/check", g.Protect(authz.StacksRead, h.checkGitOps))
	r.Method(http.MethodPost, "/gitops/apply", g.Protect(authz.StacksDeploy, h.applyGitOps(g)))
}

func (h *Handler) gitopsSettings(ctx context.Context) (GitOpsSettings, error) {
	var s GitOpsSettings
	v, err := h.Settings.GetSetting(ctx, gitopsSetting)
	if store.IsNotFound(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal([]byte(v), &s)
	return s, err
}

func (h *Handler) getGitOps(w http.ResponseWriter, r *http.Request) {
	s, err := h.gitopsSettings(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.gitops.mu.Lock()
	plan := h.gitops.plan
	h.gitops.mu.Unlock()
	httpjson.Write(w, http.StatusOK, map[string]any{"settings": s, "plan": plan})
}

func (h *Handler) putGitOps(w http.ResponseWriter, r *http.Request) {
	var s GitOpsSettings
	if !httpjson.Decode(w, r, &s) {
		return
	}
	s.RepoURL, s.Path = strings.TrimSpace(s.RepoURL), strings.Trim(strings.TrimSpace(s.Path), "/")
	if s.Branch == "" {
		s.Branch = "main"
	}
	switch {
	case s.RepoURL == "":
		// No repository: stacks as code is off.
		if _, err := h.Settings.DeleteSetting(r.Context(), gitopsSetting); err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		h.gitops.mu.Lock()
		h.gitops.plan = nil
		h.gitops.mu.Unlock()
		httpjson.Write(w, http.StatusOK, map[string]any{"settings": GitOpsSettings{}})
		return
	case gitrepo.ValidateURL(s.RepoURL, h.GitStacks.AllowFile) != nil:
		httpjson.WriteErr(w, r, h.Logger, gitrepo.ValidateURL(s.RepoURL, h.GitStacks.AllowFile))
		return
	case strings.HasPrefix(s.Branch, "refs/") || gitrepo.ValidateRef(s.Branch) != nil:
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: branch %q", errdefs.ErrInvalidArgument, s.Branch))
		return
	case s.Path != "" && (path.Clean(s.Path) != s.Path || strings.HasPrefix(s.Path, "..")):
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: the directory must be a relative path without . or .. parts", errdefs.ErrInvalidArgument))
		return
	case !slices.Contains(pollIntervals, s.PollInterval):
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: pollInterval must be one of %v seconds", errdefs.ErrInvalidArgument, pollIntervals))
		return
	case s.CredentialID < 0:
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: invalid credential", errdefs.ErrInvalidArgument))
		return
	}
	b, _ := json.Marshal(s)
	if err := h.Settings.SetSetting(r.Context(), db.SetSettingParams{Key: gitopsSetting, Value: string(b), Now: time.Now().Unix()}); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"settings": s})
}

// checkout clones the configured branch into a temporary directory; the caller removes it.
func (h *Handler) gitopsCheckout(ctx context.Context, s GitOpsSettings) (string, gitrepo.Commit, error) {
	if s.RepoURL == "" {
		return "", gitrepo.Commit{}, fmt.Errorf("%w: no repository is configured", errdefs.ErrFailedPrecondition)
	}
	var cred *int64
	if s.CredentialID > 0 {
		cred = &s.CredentialID
	}
	o, err := h.GitStacks.RepoOptions(ctx, s.RepoURL, cred)
	if err != nil {
		return "", gitrepo.Commit{}, err
	}
	o.Ref = s.Branch
	tmp, err := os.MkdirTemp("", "nerdui-gitops-")
	if err != nil {
		return "", gitrepo.Commit{}, err
	}
	dir := filepath.Join(tmp, "repo")
	c, _, err := gitrepo.Clone(ctx, dir, o)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return "", c, err
	}
	return tmp, c, nil
}

// gitopsPlan compares the repository with every reachable host. It returns the desired stacks
// too, for applying.
func (h *Handler) gitopsPlan(ctx context.Context, s GitOpsSettings) (*GitOpsPlan, map[string][]gitops.Stack, error) {
	tmp, commit, err := h.gitopsCheckout(ctx, s)
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // temporary
	root := filepath.Join(tmp, "repo", filepath.FromSlash(s.Path))
	desired, err := gitops.Load(root)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the repository: %w", errdefs.ErrInvalidArgument, err)
	}
	plan := &GitOpsPlan{Commit: commit, CheckedAt: time.Now().UTC(), Changes: []gitops.Change{},
		Unavailable: []string{}, Unknown: []string{}, NotInRepository: []string{}}
	known := map[string]bool{}
	for _, e := range h.Envs.List() {
		known[e.ID] = true
	}
	if h.EnvStore != nil {
		stored, err := h.EnvStore.ListEnvironments(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range stored {
			known[e.ID] = true
		}
	}
	reachable, err := h.reachableEnvironments(ctx)
	if err != nil {
		return nil, nil, err
	}
	op := &groupOp{h: h, user: "nerdui (GitOps)", userID: "0"}
	for _, env := range slices.Sorted(mapKeys(desired)) {
		switch {
		case !known[env]:
			plan.Unknown = append(plan.Unknown, env)
			continue
		case !slices.Contains(reachable, env):
			plan.Unavailable = append(plan.Unavailable, env)
			continue
		}
		var cur struct {
			Stacks []gitops.Stack `json:"stacks"`
		}
		if _, err := op.call(ctx, http.MethodGet, "/api/v1/environments/"+url.PathEscape(env)+"/stacks-export", nil, &cur); err != nil {
			plan.Unavailable = append(plan.Unavailable, env)
			continue
		}
		plan.Changes = append(plan.Changes, gitops.Diff(env, desired[env], cur.Stacks)...)
	}
	for _, env := range reachable {
		if _, ok := desired[env]; !ok {
			plan.NotInRepository = append(plan.NotInRepository, env)
		}
	}
	return plan, desired, nil
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// remember stores a plan as the last one.
func (h *Handler) remember(p *GitOpsPlan) {
	h.gitops.mu.Lock()
	h.gitops.plan = p
	h.gitops.mu.Unlock()
}

// POST /api/v1/gitops/check: compares the repository with the hosts now.
func (h *Handler) checkGitOps(w http.ResponseWriter, r *http.Request) {
	s, err := h.gitopsSettings(r.Context())
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	plan, _, err := h.gitopsPlan(r.Context(), s)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.remember(plan)
	httpjson.Write(w, http.StatusOK, plan)
}

// POST /api/v1/gitops/apply: applies the checked commit as a job.
func (h *Handler) applyGitOps(g *authz.Guard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.Allowed(r, authz.StacksWrite) {
			httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden, "applying the repository needs stacks:write too")
			return
		}
		var req GitOpsApplyRequest
		if !httpjson.Decode(w, r, &req) {
			return
		}
		ctx := r.Context()
		s, err := h.gitopsSettings(ctx)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		plan, desired, err := h.gitopsPlan(ctx, s)
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		h.remember(plan)
		if req.Commit == "" || plan.Commit.Hash != req.Commit {
			httpjson.WriteError(w, http.StatusConflict, httpjson.CodeConflict,
				fmt.Sprintf("the branch is at %s now: check again and review the changes", shortHash(plan.Commit.Hash)))
			return
		}
		op := newGroupOp(h, r, 1, 0)
		job, err := h.Jobs.Start(jobs.Spec{
			Values: r.Context(),
			Kind:   "gitops.apply", Title: "Apply stacks from " + s.RepoURL + " (" + shortHash(plan.Commit.Hash) + ")",
			Resource: "gitops", Action: string(authz.StacksDeploy), User: op.user,
		}, func(ctx context.Context, out *jobs.Output) error {
			op.out = out
			return op.applyPlan(ctx, plan, desired, req, out)
		})
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		h.log().Info("gitops apply started", "commit", plan.Commit.Hash, "changes", len(plan.Changes), "user", op.user)
		httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job})
	}
}

func shortHash(h string) string { return h[:min(7, len(h))] }

func (d *groupOp) applyPlan(ctx context.Context, plan *GitOpsPlan, desired map[string][]gitops.Stack, req GitOpsApplyRequest, out *jobs.Output) error {
	failed := 0
	for _, c := range plan.Changes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		key := c.Environment + "/" + c.Stack
		var want gitops.Stack
		for _, s := range desired[c.Environment] {
			if s.Name == c.Stack {
				want = s
			}
		}
		err := d.applyChange(ctx, c, want, req)
		switch {
		case errors.Is(err, errSkipped):
			out.SetResult(key, "skipped")
		case err != nil:
			failed++
			out.SetResult(key, "failed: "+err.Error())
			d.logf(key, "\x1b[31mfailed: %v\x1b[0m", err)
		default:
			out.SetResult(key, c.Action)
		}
	}
	_, _ = fmt.Fprintf(out, "\r\n\x1b[1mApplied %s: %d changes, %d failed\x1b[0m\r\n", shortHash(plan.Commit.Hash), len(plan.Changes), failed)
	if failed > 0 {
		return fmt.Errorf("%d changes failed", failed)
	}
	return nil
}

var errSkipped = errors.New("skipped")

func (d *groupOp) applyChange(ctx context.Context, c gitops.Change, want gitops.Stack, req GitOpsApplyRequest) error {
	env, name := c.Environment, c.Stack
	key := env + "/" + name
	base := "/api/v1/environments/" + url.PathEscape(env) + "/stacks"
	stack := base + "/" + url.PathEscape(name)
	switch c.Action {
	case gitops.ActionConflict:
		d.logf(key, "skipped: %s", strings.Join(c.Details, "; "))
		return errSkipped
	case gitops.ActionExtra:
		if !req.RemoveExtra {
			d.logf(key, "not in the repository: kept")
			return errSkipped
		}
		d.logf(key, "removing")
		return d.runJob(ctx, env, http.MethodDelete, stack+"?confirm="+url.QueryEscape(name), nil)
	case gitops.ActionCreate:
		if want.Mode == gitops.ModeGit {
			d.logf(key, "cloning %s", want.Git.URL)
			if err := d.runJob(ctx, env, http.MethodPost, base+"/git", map[string]any{
				"name": name, "url": want.Git.URL, "ref": want.Git.Ref, "composePath": want.Git.ComposePath,
			}); err != nil {
				return err
			}
		} else {
			d.logf(key, "creating")
			vars := []map[string]any{}
			for _, k := range slices.Sorted(mapKeys(want.Variables)) {
				vars = append(vars, map[string]any{"name": k, "value": want.Variables[k]})
			}
			if _, err := d.call(ctx, http.MethodPost, base, map[string]any{"name": name, "compose": want.Compose, "variables": vars}, nil); err != nil {
				return err
			}
		}
	case gitops.ActionUpdate:
		if want.Mode != gitops.ModeGit && slices.ContainsFunc(c.Details, func(s string) bool { return strings.HasPrefix(s, "update ") }) {
			var f struct {
				Version string `json:"version"`
			}
			if _, err := d.call(ctx, http.MethodGet, stack+"/files/compose", nil, &f); err != nil {
				return err
			}
			d.logf(key, "updating the compose file")
			if _, err := d.call(ctx, http.MethodPut, stack+"/files/compose", map[string]string{"content": want.Compose, "version": f.Version}, nil); err != nil {
				return err
			}
		}
		for _, det := range c.Details {
			if k, ok := strings.CutPrefix(det, "set variable "); ok {
				v := want.Variables[k]
				if _, err := d.call(ctx, http.MethodPut, stack+"/variables/"+url.PathEscape(k), map[string]any{"value": v}, nil); err != nil {
					return err
				}
			}
		}
		if len(c.Details) == 0 {
			// Only missing secrets: nothing to write.
			d.logf(key, "missing secrets: %s", strings.Join(c.MissingSecrets, ", "))
			return nil
		}
	}
	if len(c.MissingSecrets) > 0 {
		d.logf(key, "set these secrets on the host: %s", strings.Join(c.MissingSecrets, ", "))
	}
	if !req.Deploy {
		return nil
	}
	return d.deployWhereRunning(ctx, env, name, c.Action == gitops.ActionCreate)
}

// deployWhereRunning runs compose up for a stack in the namespaces where it has containers, or
// a new stack in the environment's default namespace.
func (d *groupOp) deployWhereRunning(ctx context.Context, env, name string, isNew bool) error {
	var list struct {
		Stacks []struct {
			Name       string `json:"name"`
			Namespace  string `json:"namespace"`
			Containers int    `json:"containers"`
		} `json:"stacks"`
	}
	base := "/api/v1/environments/" + url.PathEscape(env) + "/stacks"
	if _, err := d.call(ctx, http.MethodGet, base+"?namespace=*", nil, &list); err != nil {
		return err
	}
	var namespaces []string
	for _, s := range list.Stacks {
		if s.Name == name && (s.Containers > 0 || isNew) {
			namespaces = append(namespaces, s.Namespace)
		}
	}
	for _, ns := range namespaces {
		d.logf(env+"/"+name, "deploying in %s", ns)
		if err := d.runJob(ctx, env, http.MethodPost, base+"/"+url.PathEscape(name)+"/up?namespace="+url.QueryEscape(ns), map[string]any{"pull": true}); err != nil {
			return err
		}
	}
	return nil
}

// runJob calls an endpoint that starts a job of an environment and waits for it.
func (d *groupOp) runJob(ctx context.Context, env, method, p string, body any) error {
	var started struct {
		Job jobs.Job `json:"job"`
	}
	if _, err := d.call(ctx, method, p, body, &started); err != nil {
		return err
	}
	if started.Job.ID == "" {
		return nil
	}
	j, err := d.waitJob(ctx, env, started.Job.ID)
	if err != nil {
		return err
	}
	if j.Status != jobs.StatusSucceeded {
		return fmt.Errorf("%s: %s", j.Title, nonEmptyStr(j.Error, j.Status))
	}
	return nil
}

func nonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// RunGitOps compares the repository with the hosts every poll interval and announces new
// differences once per commit, until ctx ends.
func (h *Handler) RunGitOps(ctx context.Context) {
	if h.Settings == nil || h.GitStacks == nil || h.Local == nil {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s, err := h.gitopsSettings(ctx)
		if err != nil || s.RepoURL == "" || s.PollInterval == 0 {
			continue
		}
		h.gitops.mu.Lock()
		last := h.gitops.plan
		h.gitops.mu.Unlock()
		if last != nil && time.Since(last.CheckedAt) < time.Duration(s.PollInterval)*time.Second {
			continue
		}
		plan, _, err := h.gitopsPlan(ctx, s)
		if err != nil {
			h.remember(&GitOpsPlan{CheckedAt: time.Now().UTC(), Error: err.Error(), Changes: []gitops.Change{}})
			h.log().Warn("gitops check failed", "error", err)
			continue
		}
		h.remember(plan)
		applicable := slices.ContainsFunc(plan.Changes, func(c gitops.Change) bool { return c.Action != gitops.ActionExtra })
		h.gitops.mu.Lock()
		announce := applicable && h.gitops.announced != plan.Commit.Hash
		if announce {
			h.gitops.announced = plan.Commit.Hash
		}
		h.gitops.mu.Unlock()
		if announce && h.Notifier != nil {
			h.Notifier.Notify(notify.Event{
				Kind: notify.KindGitUpdate, Severity: notify.SeverityInfo,
				Title:   "The stacks repository differs from the hosts",
				Message: fmt.Sprintf("%d changes at %s %s: review and apply them under Settings → Stacks as code.", len(plan.Changes), shortHash(plan.Commit.Hash), plan.Commit.Message),
				Object:  "gitops@" + shortHash(plan.Commit.Hash),
			})
		}
	}
}

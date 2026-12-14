// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package scheduler

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/backup"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/volbackup"
	"github.com/pessom/nerdui/internal/webhooks"
)

type fakeRuntime struct {
	runtime.Runtime
	sys *fakeSystem
}

func (f fakeRuntime) System() runtime.System { return f.sys }

type fakeSystem struct {
	runtime.System
	mu     sync.Mutex
	prunes []runtime.PruneOptions
	block  chan struct{}
}

func (f *fakeSystem) Nerdctl(context.Context) runtime.NerdctlStatus {
	return runtime.NerdctlStatus{Compatible: true}
}

func (f *fakeSystem) Prune(ctx context.Context, _ string, opts runtime.PruneOptions, _ io.Writer) error {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prunes = append(f.prunes, opts)
	return nil
}

type fakeActions struct {
	jobs *jobs.Manager
	got  []webhooks.Action
	err  error
}

func (f *fakeActions) StartAction(_ context.Context, a webhooks.Action) (jobs.Job, error) {
	f.got = append(f.got, a)
	return f.jobs.Start(jobs.Spec{Kind: "x", Title: "x", User: a.User}, func(context.Context, *jobs.Output) error { return f.err })
}

type harness struct {
	s   *Service
	sys *fakeSystem
	act *fakeActions
	now time.Time
	st  *store.Store
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	data := t.TempDir()
	st, err := store.Open(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := jobs.NewManager()
	t.Cleanup(m.Close)
	h := &harness{sys: &fakeSystem{}, now: time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC), st: st}
	h.act = &fakeActions{jobs: m}
	h.s = &Service{
		Store: st.Write(), Jobs: m, Actions: h.act, Location: time.UTC, Poll: 5 * time.Millisecond,
		Environments: environment.NewRegistry(&environment.Environment{ID: "local", Runtime: fakeRuntime{sys: h.sys}}),
		Backup:       &backup.Source{Store: st, DataDir: data, StacksDir: filepath.Join(data, "stacks")},
		Now:          func() time.Time { return h.now },
	}
	return h
}

// waitRun waits until the newest run of a schedule is not running.
func (h *harness) waitRun(t *testing.T, id int64) Run {
	t.Helper()
	// Encrypted backups derive their key with Argon2: several seconds on a busy CI runner.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		runs, err := h.s.Runs(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) > 0 && runs[0].Status != StatusRunning {
			return runs[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return Run{}
}

func TestValidation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for name, in := range map[string]Input{
		"bad cron":         {Name: "a", Kind: KindPrune, Environment: "local", Namespace: "default", Cron: "every day", Options: Options{Images: true}},
		"nothing to prune": {Name: "a", Kind: KindPrune, Environment: "local", Namespace: "default", Cron: "@daily"},
		"no env":           {Name: "a", Kind: KindPrune, Environment: "nas", Namespace: "default", Cron: "@daily", Options: Options{Images: true}},
		"no target":        {Name: "a", Kind: KindStackRedeploy, Environment: "local", Namespace: "default", Cron: "@daily"},
		"no password":      {Name: "a", Kind: KindBackup, Cron: "@daily"},
		"short password":   {Name: "a", Kind: KindBackup, Cron: "@daily", Password: "short"},
		"relative dir":     {Name: "a", Kind: KindBackup, Cron: "@daily", Password: "correct horse battery", Options: Options{Directory: "backups"}},
		"unknown kind":     {Name: "a", Kind: "reboot", Cron: "@daily"},
		"no name":          {Kind: KindImageUpdates, Environment: "local", Cron: "@daily"},
	} {
		if _, err := h.s.Create(ctx, in, "admin"); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%s: %v", name, err)
		}
	}

	b, err := h.s.Create(ctx, Input{Name: "nightly", Kind: KindBackup, Cron: "0 3 * * *", Password: "correct horse battery", Enabled: true}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !b.HasPassword || b.Options.Keep != DefaultBackupKeep || b.Options.Directory != filepath.Join(h.s.Backup.DataDir, "backups") {
		t.Errorf("backup %+v", b)
	}
	if b.NextRunAt == nil || !b.NextRunAt.Equal(time.Date(2027, 3, 2, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("next run %v", b.NextRunAt)
	}
	// Editing without a password keeps the stored one.
	b, err = h.s.Update(ctx, b.ID, Input{Name: "nightly", Kind: KindBackup, Cron: "@weekly", Enabled: false, Options: Options{Keep: 3}})
	if err != nil || !b.HasPassword || b.Options.Keep != 3 || b.NextRunAt != nil {
		t.Errorf("update %+v %v", b, err)
	}
	if _, err := h.s.Create(ctx, Input{Name: "nightly", Kind: KindImageUpdates, Environment: "local", Cron: "@daily"}, ""); !errdefs.IsAlreadyExists(err) {
		t.Errorf("duplicate name: %v", err)
	}
	if err := h.s.Delete(ctx, 999); !errdefs.IsNotFound(err) {
		t.Errorf("delete missing: %v", err)
	}
}

func TestTickRunsDueSchedules(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, err := h.s.Create(ctx, Input{
		Name: "prune", Kind: KindPrune, Environment: "local", Namespace: "default", Cron: "*/5 * * * *",
		Options: Options{Images: true, AllImages: true}, Enabled: true,
	}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	off, err := h.s.Create(ctx, Input{Name: "off", Kind: KindPrune, Environment: "local", Namespace: "default", Cron: "* * * * *", Options: Options{Containers: true}}, "admin")
	if err != nil {
		t.Fatal(err)
	}

	h.s.Tick(ctx) // 10:00 — created now, next is 10:05
	h.now = h.now.Add(5 * time.Minute)
	h.s.Tick(ctx)
	run := h.waitRun(t, p.ID)
	if run.Status != StatusSucceeded || run.Trigger != TriggerSchedule || run.JobID == "" {
		t.Errorf("run %+v", run)
	}
	if len(h.sys.prunes) != 1 || !h.sys.prunes[0].AllImages {
		t.Errorf("prunes %+v", h.sys.prunes)
	}
	// Not again until 10:10.
	h.s.Tick(ctx)
	if runs, _ := h.s.Runs(ctx, p.ID); len(runs) != 1 {
		t.Errorf("runs %d", len(runs))
	}
	if runs, _ := h.s.Runs(ctx, off.ID); len(runs) != 0 {
		t.Errorf("disabled schedule ran %d times", len(runs))
	}
	list, _ := h.s.List(ctx)
	for _, v := range list {
		if v.ID == p.ID && (v.LastStatus != StatusSucceeded || v.NextRunAt == nil || !v.NextRunAt.Equal(time.Date(2027, 3, 1, 10, 10, 0, 0, time.UTC))) {
			t.Errorf("after the run: %+v", v)
		}
	}

	// A disabled schedule runs on request.
	if _, err := h.s.RunNow(ctx, off.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if run := h.waitRun(t, off.ID); run.Trigger != TriggerManual || run.Status != StatusSucceeded {
		t.Errorf("manual run %+v", run)
	}
}

func TestSkipWhileRunning(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.sys.block = make(chan struct{})
	p, err := h.s.Create(ctx, Input{Name: "p", Kind: KindPrune, Environment: "local", Namespace: "default", Cron: "@daily", Options: Options{Containers: true}, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.RunNow(ctx, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.RunNow(ctx, p.ID, ""); !errdefs.IsConflict(err) {
		t.Errorf("second run: %v", err)
	}
	close(h.sys.block)
	runs, _ := h.s.Runs(ctx, p.ID)
	if len(runs) != 2 || runs[0].Status != StatusSkipped {
		t.Errorf("runs %+v", runs)
	}
	h.waitRun(t, p.ID)
}

func TestActionRuns(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	s, err := h.s.Create(ctx, Input{Name: "nightly redeploy", Kind: KindStackRedeploy, Environment: "local", Namespace: "default", Target: "shop", Cron: "@daily", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.RunNow(ctx, s.ID, ""); err != nil {
		t.Fatal(err)
	}
	if run := h.waitRun(t, s.ID); run.Status != StatusSucceeded {
		t.Errorf("run %+v", run)
	}
	a := h.act.got[0]
	if a.TargetKind != "stack" || a.Action != "redeploy" || a.Target != "shop" || a.User != User || a.Label != "schedule nightly redeploy" {
		t.Errorf("action %+v", a)
	}
	h.act.err = errors.New("pull failed")
	if _, err := h.s.RunNow(ctx, s.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if run := h.waitRun(t, s.ID); run.Status != StatusFailed || run.Message != "pull failed" {
		t.Errorf("failed run %+v", run)
	}
}

// Start and stop at set times (#23) run the matching action as is.
func TestStartStopRuns(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for i, k := range []string{KindContainerStop, KindStackStart} {
		s, err := h.s.Create(ctx, Input{Name: k, Kind: k, Environment: "local", Namespace: "default", Target: "web", Cron: "0 19 * * 1-5", Enabled: true}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.s.RunNow(ctx, s.ID, ""); err != nil {
			t.Fatal(err)
		}
		if run := h.waitRun(t, s.ID); run.Status != StatusSucceeded {
			t.Errorf("%s run %+v", k, run)
		}
		target, action, _ := strings.Cut(k, ".")
		if a := h.act.got[i]; a.TargetKind != target || a.Action != action || a.Target != "web" {
			t.Errorf("%s action %+v", k, a)
		}
	}
	if _, err := h.s.Create(ctx, Input{Name: "no target", Kind: KindContainerStart, Environment: "local", Namespace: "default", Cron: "@daily"}, ""); err == nil {
		t.Error("a start without a target was accepted")
	}
}

// Scanning the images of a namespace on a schedule (#48): a namespace, no target.
func TestImagesScanSchedule(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.s.Create(ctx, Input{Name: "scan", Kind: KindImagesScan, Environment: "local", Cron: "@weekly"}, ""); err == nil {
		t.Error("a scan without a namespace was accepted")
	}
	s, err := h.s.Create(ctx, Input{Name: "scan", Kind: KindImagesScan, Environment: "local", Namespace: "default", Target: "x", Cron: "@weekly"}, "")
	if err != nil || s.Target != "" {
		t.Fatalf("create = %+v, %v", s, err)
	}
	// Without a scanner the run fails clearly.
	if _, err := h.s.RunNow(ctx, s.ID, ""); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("run without a scanner: %v", err)
	}
}

func TestScheduledBackups(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "backups")
	s, err := h.s.Create(ctx, Input{Name: "b", Kind: KindBackup, Cron: "@daily", Password: "correct horse battery", Options: Options{Directory: dir, Keep: 2}}, "")
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := h.s.RunNow(ctx, s.ID, ""); err != nil {
			t.Fatal(err)
		}
		if run := h.waitRun(t, s.ID); run.Status != StatusSucceeded {
			t.Fatalf("run %+v", run)
		}
		h.now = h.now.Add(time.Hour)
	}
	files, _ := filepath.Glob(filepath.Join(dir, BackupPattern))
	if len(files) != 2 || filepath.Base(files[0]) != backup.FileName(h.now.Add(-2*time.Hour)) {
		t.Errorf("files %v", files)
	}
	if fi, err := os.Stat(files[1]); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", fi.Mode(), err)
	}
}

func TestMigrateImageChecks(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	settings := h.st.Write()
	interval := func(context.Context, string) (time.Duration, error) { return 12 * time.Hour, nil }
	for range 2 {
		if err := h.s.MigrateImageChecks(ctx, settings, []string{"local"}, interval); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := h.s.List(ctx)
	if len(list) != 1 || list[0].Kind != KindImageUpdates || list[0].Cron != "0 */12 * * *" || !list[0].Enabled {
		t.Fatalf("schedules %+v", list)
	}
	if n := h.s.NextOf(ctx, KindImageUpdates, "local"); n == nil || !n.Equal(time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("next %v", n)
	}
	// Removed by the user: not created again.
	_ = h.s.Delete(ctx, list[0].ID)
	_ = h.s.MigrateImageChecks(ctx, settings, []string{"local"}, interval)
	if list, _ := h.s.List(ctx); len(list) != 0 {
		t.Errorf("recreated: %+v", list)
	}
	if expr, on := intervalCron(0); on || expr == "" {
		t.Errorf("off: %s %v", expr, on)
	}
}

// TestHostScripts runs scripts on the host on a schedule (#105, ADR-0071): only where the host
// allows it; the end of the output is kept with the run.
func TestHostScripts(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	in := Input{Name: "cleanup", Kind: KindHostScript, Environment: "local", Target: "echo hi", Cron: "@daily"}
	if _, err := h.s.Create(ctx, in, ""); !errdefs.IsInvalidArgument(err) || !strings.Contains(err.Error(), "--enable-host-shell") {
		t.Fatalf("scripts off: %v", err)
	}
	h.s.HostScripts = true
	var ran []string
	h.s.RunScript = func(ctx context.Context, script string, out io.Writer) (int, error) {
		ran = append(ran, script)
		_, _ = io.WriteString(out, strings.Repeat("x", MaxRunOutput)+"tail of the output\n")
		switch script {
		case "fail":
			return 2, nil
		case "slow":
			<-ctx.Done()
			return -1, ctx.Err()
		}
		return 0, nil
	}
	for name, bad := range map[string]Input{
		"empty":   {Name: "x", Kind: KindHostScript, Environment: "local", Target: " ", Cron: "@daily"},
		"timeout": {Name: "x", Kind: KindHostScript, Environment: "local", Target: "x", Cron: "@daily", Options: Options{Timeout: MaxScriptTimeout + 1}},
		"big":     {Name: "x", Kind: KindHostScript, Environment: "local", Target: strings.Repeat("x", MaxScript+1), Cron: "@daily"},
	} {
		if _, err := h.s.Create(ctx, bad, ""); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s, err := h.s.Create(ctx, Input{Name: "cleanup", Kind: KindHostScript, Environment: "local", Namespace: "default", Target: "echo hi", Cron: "@daily"}, "")
	if err != nil || s.Options.Timeout != DefaultScriptTimeout || s.Namespace != "" {
		t.Fatalf("create = %+v, %v", s, err)
	}
	if _, err := h.s.RunNow(ctx, s.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	run := h.waitRun(t, s.ID)
	if run.Status != StatusSucceeded || len(run.Output) != MaxRunOutput || !strings.HasSuffix(run.Output, "tail of the output\n") {
		t.Fatalf("run = %s %q… (%d bytes)", run.Status, run.Message, len(run.Output))
	}

	in = Input{Name: "cleanup", Kind: KindHostScript, Environment: "local", Target: "fail", Cron: "@daily"}
	if _, err := h.s.Update(ctx, s.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.RunNow(ctx, s.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if run := h.waitRun(t, s.ID); run.Status != StatusFailed || run.Message != "the script exited with code 2" {
		t.Fatalf("failing run = %+v", run)
	}

	in.Target, in.Options = "slow", Options{Timeout: 1}
	if _, err := h.s.Update(ctx, s.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.RunNow(ctx, s.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if run := h.waitRun(t, s.ID); run.Status != StatusFailed || !strings.Contains(run.Message, "did not finish within 1s") {
		t.Fatalf("slow run = %+v", run)
	}
	// Turned off later: runs fail instead of running.
	h.s.HostScripts = false
	if _, err := h.s.RunNow(ctx, s.ID, "admin"); err == nil || len(ran) != 3 {
		t.Fatalf("run while off: %v, ran %v", err, ran)
	}
}

func TestTail(t *testing.T) {
	if got := tail("abc", 5); got != "abc" {
		t.Errorf("short = %q", got)
	}
	if got := tail("aéb", 2); got != "b" {
		t.Errorf("cut inside a character = %q", got)
	}
}

// TestScheduledBackupsToTarget writes backups of nerdui to a backup target and keeps the newest
// (#109); a target in use by such a schedule cannot be deleted.
func TestScheduledBackupsToTarget(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.s.Volumes = &volbackup.Service{Store: h.st.Write(), InUse: h.s.TargetUsers, Now: func() time.Time { return h.now }}
	dir := t.TempDir()
	target, err := h.s.Volumes.Create(ctx, volbackup.TargetInput{Name: "nas", Kind: volbackup.KindLocal, Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.Create(ctx, Input{Name: "x", Kind: KindBackup, Cron: "@daily", Password: "correct horse battery", Options: Options{TargetID: 999}}, ""); err == nil {
		t.Fatal("an unknown target was accepted")
	}
	if _, err := h.s.Create(ctx, Input{Name: "x", Kind: KindBackup, Cron: "@daily", Password: "correct horse battery", Options: Options{TargetID: -1}}, ""); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("no target chosen: %v", err)
	}
	s, err := h.s.Create(ctx, Input{Name: "b", Kind: KindBackup, Cron: "@daily", Password: "correct horse battery",
		Options: Options{TargetID: target.ID, Keep: 2, Directory: "/ignored"}}, "")
	if err != nil || s.Options.Directory != "" || s.Options.TargetID != target.ID {
		t.Fatalf("create = %+v, %v", s, err)
	}
	for range 3 {
		if _, err := h.s.RunNow(ctx, s.ID, ""); err != nil {
			t.Fatal(err)
		}
		if run := h.waitRun(t, s.ID); run.Status != StatusSucceeded {
			t.Fatalf("run %+v", run)
		}
		h.now = h.now.Add(time.Hour)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "nerdui-backups", BackupPattern))
	if len(files) != 2 || filepath.Base(files[1]) != backup.FileName(h.now.Add(-time.Hour)) {
		t.Fatalf("files %v", files)
	}
	if err := h.s.Volumes.Delete(ctx, target.ID); err == nil || !strings.Contains(err.Error(), "b") {
		t.Fatalf("delete a target in use = %v", err)
	}
}

func TestStacksGitBackupSchedule(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	in := Input{Name: "git", Kind: KindStacksGitBackup, Environment: "local", Cron: "@daily",
		Options: Options{RepoURL: "https://git.example/ops/config.git", RepoPath: "/hosts/"}}
	if _, err := h.s.Create(ctx, in, ""); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("without publishing: %v", err)
	}
	var got Options
	h.s.PublishStacks = func(_ context.Context, o Options, _ time.Time, out io.Writer) error {
		got = o
		_, _ = io.WriteString(out, "Committed abc1234 to main\n")
		return nil
	}
	s, err := h.s.Create(ctx, in, "")
	if err != nil || s.Environment != "" || s.Options.RepoBranch != "main" || s.Options.RepoPath != "hosts" {
		t.Fatalf("create = %+v, %v", s, err)
	}
	for name, o := range map[string]Options{
		"url":    {RepoURL: "ftp://x/y"},
		"file":   {RepoURL: "file:///tmp/x"},
		"path":   {RepoURL: "https://g/x.git", RepoPath: "../x"},
		"branch": {RepoURL: "https://g/x.git", RepoBranch: "refs/heads/x"},
	} {
		bad := in
		bad.Name, bad.Options = "bad-"+name, o
		if _, err := h.s.Create(ctx, bad, ""); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := h.s.RunNow(ctx, s.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	run := h.waitRun(t, s.ID)
	if run.Status != StatusSucceeded || got.RepoURL != in.Options.RepoURL || !strings.Contains(run.Output, "Committed") {
		t.Fatalf("run = %+v, options %+v", run, got)
	}
}

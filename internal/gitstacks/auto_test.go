// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package gitstacks

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/notify"
	"github.com/pessom/nerdui/internal/store/db"
)

// syncJobs runs jobs inline.
type syncJobs struct{ got []jobs.Spec }

func (j *syncJobs) Start(spec jobs.Spec, fn jobs.Func) (jobs.Job, error) {
	j.got = append(j.got, spec)
	return jobs.Job{}, fn(context.Background(), &jobs.Output{})
}

func TestAutoSettingsAndWebhook(t *testing.T) {
	ctx := context.Background()
	src := newSource(t)
	src.commit(map[string]string{"compose.yaml": "services: {}\n"}, "first")
	s := newService(t)
	if _, err := s.Create(ctx, CreateRequest{Name: "web", URL: "file://" + src.dir}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		mode     string
		interval int64
	}{{"sometimes", 0}, {AutoDeploy, 1}, {AutoNotify, -60}} {
		if err := s.SetAuto(ctx, "web", c.mode, c.interval); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if err := s.SetAuto(ctx, "ghost", AutoOff, 0); !errdefs.IsNotFound(err) {
		t.Errorf("unknown: %v", err)
	}
	token, err := s.NewWebhook(ctx, "web")
	if err != nil || len(token) < 40 {
		t.Fatalf("token %q %v", token, err)
	}
	if row, err := s.ByWebhook(ctx, token); err != nil || row.Name != "web" || strings.Contains(row.WebhookHash, token) {
		t.Errorf("by webhook %+v %v", row, err)
	}
	again, _ := s.NewWebhook(ctx, "web")
	if _, err := s.ByWebhook(ctx, token); !errdefs.IsNotFound(err) {
		t.Errorf("replaced token still valid: %v", err)
	}
	if err := s.DeleteWebhook(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{again, ""} {
		if _, err := s.ByWebhook(ctx, tok); !errdefs.IsNotFound(err) {
			t.Errorf("%q after delete: %v", tok, err)
		}
	}
}

func TestAutoPoll(t *testing.T) {
	ctx := context.Background()
	src := newSource(t)
	src.commit(map[string]string{"compose.yaml": "services: {}\n"}, "first")
	s := newService(t)
	now := time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	if _, err := s.Create(ctx, CreateRequest{Name: "web", URL: "file://" + src.dir}); err != nil {
		t.Fatal(err)
	}
	var events []notify.Event
	runner := &syncJobs{}
	a := &Auto{Service: s, Jobs: runner, Notify: func(e notify.Event) { events = append(events, e) }}

	// Off: never checked.
	a.Poll(ctx)
	if row, _ := s.Get(ctx, "web"); row.CheckedAt != 0 {
		t.Fatalf("checked while off: %+v", row)
	}

	// Notify: a new commit is announced once.
	if err := s.SetAuto(ctx, "web", AutoNotify, 300); err != nil {
		t.Fatal(err)
	}
	a.Poll(ctx)
	if row, _ := s.Get(ctx, "web"); row.CheckedAt != now.UnixMilli() || row.RemoteHash != "" || len(events) != 0 {
		t.Fatalf("up to date: %+v %v", row, events)
	}
	second := src.commit(map[string]string{"compose.yaml": "services: {web: {image: nginx}}\n"}, "second")
	now = now.Add(time.Minute)
	a.Poll(ctx) // the interval has not elapsed
	if row, _ := s.Get(ctx, "web"); row.RemoteHash != "" {
		t.Fatalf("polled too early: %+v", row)
	}
	now = now.Add(5 * time.Minute)
	a.Poll(ctx)
	now = now.Add(5 * time.Minute)
	a.Poll(ctx)
	row, _ := s.Get(ctx, "web")
	if row.RemoteHash != second.String() || len(events) != 1 || events[0].Kind != notify.KindGitUpdate || len(runner.got) != 0 {
		t.Fatalf("notify: %+v %+v %v", row, events, runner.got)
	}

	// A failed check is recorded and cleared by the next good one.
	gitDir := src.dir + "/.git"
	if err := os.Rename(gitDir, gitDir+".off"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CheckRemote(ctx, "web"); err == nil {
		t.Fatal("check of a missing repository passed")
	}
	if row, _ := s.Get(ctx, "web"); !strings.HasPrefix(row.LastError, checkFailed) || row.RemoteHash != second.String() {
		t.Errorf("failed check: %+v", row)
	}
	if err := os.Rename(gitDir+".off", gitDir); err != nil {
		t.Fatal(err)
	}

	// Deploy: pulled as a job (no environments: nothing to redeploy).
	if err := s.SetAuto(ctx, "web", AutoDeploy, 300); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	a.Poll(ctx)
	row, _ = s.Get(ctx, "web")
	if len(runner.got) != 1 || runner.got[0].User != AutoUser || row.CommitHash != second.String() || row.RemoteHash != "" || row.LastError != "" {
		t.Fatalf("deploy: %+v %+v", row, runner.got)
	}
	if len(events) != 2 || !strings.Contains(events[1].Title, "updated") {
		t.Errorf("events %+v", events)
	}
	// Events name the commit, so the notifier's deduplication keeps distinct commits apart.
	if events[0].Object != "stack/web@"+Short(second.String()) || events[1].Object != events[0].Object {
		t.Errorf("objects %q %q", events[0].Object, events[1].Object)
	}

	// The next commit is announced again, under another object.
	if err := s.SetAuto(ctx, "web", AutoNotify, 300); err != nil {
		t.Fatal(err)
	}
	third := src.commit(map[string]string{"compose.yaml": "services: {web: {image: nginx:alpine}}\n"}, "third")
	now = now.Add(10 * time.Minute)
	a.Poll(ctx)
	if len(events) != 3 || events[2].Object != "stack/web@"+Short(third.String()) {
		t.Errorf("third commit events %+v", events)
	}
}

func TestInWindow(t *testing.T) {
	p, err := windowParams("web", &Window{Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00"})
	if err != nil {
		t.Fatal(err)
	}
	r := dbStack(p)
	at := func(day, hh, mm int) time.Time { return time.Date(2027, 3, day, hh, mm, 0, 0, time.UTC) } // 2027-03-01 is a Monday
	for _, c := range []struct {
		t    time.Time
		want bool
	}{
		{at(1, 23, 0), true},  // Monday evening
		{at(2, 5, 59), true},  // Tuesday morning, after Monday
		{at(2, 6, 0), false},  // the end is excluded
		{at(1, 12, 0), false}, // Monday noon
		{at(1, 3, 0), false},  // Monday morning: Sunday is not allowed
		{at(6, 3, 0), true},   // Saturday morning, after Friday
		{at(6, 23, 0), false}, // Saturday evening
	} {
		if got := InWindow(r, c.t); got != c.want {
			t.Errorf("%s: %v, want %v", c.t.Format("Mon 15:04"), got, c.want)
		}
	}
	day, _ := windowParams("web", &Window{Days: []int{0}, Start: "10:00", End: "12:00"})
	if r := dbStack(day); !InWindow(r, at(7, 11, 0)) || InWindow(r, at(7, 12, 0)) || InWindow(r, at(1, 11, 0)) {
		t.Error("daytime window")
	}
	whole, _ := windowParams("web", &Window{Days: []int{6}, Start: "00:00", End: "00:00"})
	if r := dbStack(whole); !InWindow(r, at(6, 23, 59)) || InWindow(r, at(7, 0, 0)) {
		t.Error("whole-day window")
	}
	for _, bad := range []*Window{{Start: "25:00", End: "02:00", Days: []int{1}}, {Days: []int{7}, Start: "01:00", End: "02:00"}, {Start: "01:00", End: "02:00"}} {
		if err := CheckWindow(bad); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if !InWindow(dbStack(db.SetGitStackWindowParams{}), at(1, 1, 0)) {
		t.Error("no window must allow always")
	}
}

func dbStack(p db.SetGitStackWindowParams) db.GitStack {
	return db.GitStack{Name: p.Name, WindowDays: p.WindowDays, WindowStart: p.WindowStart, WindowEnd: p.WindowEnd}
}

// TestAutoDeployWaitsForWindow: outside the change window a new commit waits; polling deploys
// it once the window opens (#92).
func TestAutoDeployWaitsForWindow(t *testing.T) {
	ctx := context.Background()
	src := newSource(t)
	src.commit(map[string]string{"compose.yaml": "services: {}\n"}, "first")
	s := newService(t)
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.Local) // Monday noon
	s.Now = func() time.Time { return now }
	if _, err := s.Create(ctx, CreateRequest{Name: "web", URL: "file://" + src.dir}); err != nil {
		t.Fatal(err)
	}
	var events []notify.Event
	runner := &syncJobs{}
	a := &Auto{Service: s, Jobs: runner, Notify: func(e notify.Event) { events = append(events, e) }}
	if err := s.SetAuto(ctx, "web", AutoDeploy, 300); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWindow(ctx, "web", &Window{Days: []int{1}, Start: "22:00", End: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if row, _ := s.Get(ctx, "web"); WindowOf(row) == nil || WindowOf(row).Start != "22:00" {
		t.Fatalf("window = %+v", WindowOf(row))
	}
	second := src.commit(map[string]string{"compose.yaml": "services: {web: {image: nginx}}\n"}, "second")
	a.Poll(ctx)
	row, _ := s.Get(ctx, "web")
	if len(runner.got) != 0 || row.RemoteHash != second.String() || len(events) != 1 || !strings.Contains(events[0].Title, "waits") {
		t.Fatalf("outside the window: %+v %v %+v", row, runner.got, events)
	}
	now = now.Add(10*time.Hour + 5*time.Minute) // 22:05
	a.Poll(ctx)
	row, _ = s.Get(ctx, "web")
	if len(runner.got) != 1 || row.CommitHash != second.String() {
		t.Fatalf("in the window: %+v %v", row, runner.got)
	}
	if err := s.SetWindow(ctx, "web", nil); err != nil {
		t.Fatal(err)
	}
	if row, _ := s.Get(ctx, "web"); WindowOf(row) != nil {
		t.Fatal("window not cleared")
	}
}

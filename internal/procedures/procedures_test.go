// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package procedures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pessom/nerdui/internal/authz"
)

// fakeExec answers the API calls of a run and records them.
type fakeExec struct {
	mu       sync.Mutex
	calls    []string
	bodies   map[string]string
	failJobs map[string]bool // job IDs that fail
	failCall map[string]bool // paths that fail
	notified []string
	jobs     int
}

func (f *fakeExec) Members(_ context.Context, group int64) ([]string, error) {
	if group == 7 {
		return []string{"a", "b"}, nil
	}
	return nil, fmt.Errorf("no group %d", group)
}

func (f *fakeExec) Call(_ context.Context, method, path string, body, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method+" "+path)
	if body != nil {
		b, _ := json.Marshal(body)
		f.bodies[method+" "+path] = string(b)
	}
	if f.failCall[path] {
		return errors.New("refused")
	}
	var ans any
	path, _, _ = strings.Cut(path, "?")
	switch {
	case strings.HasSuffix(path, "/stacks"):
		ans = map[string]any{"stacks": []map[string]string{{"name": "web-1"}, {"name": "web-2"}, {"name": "db"}}}
	case strings.HasSuffix(path, "/containers"):
		ans = map[string]any{"containers": []map[string]string{{"id": "c1", "name": "cache"}, {"id": "c2", "name": "proxy"}}}
	case strings.HasSuffix(path, "/spec"):
		ans = map[string]any{"spec": map[string]any{"name": "cache", "image": "redis:7"}}
	case method == "POST" && !strings.Contains(path, "/containers/c1/") || strings.HasSuffix(path, "/recreate"):
		f.jobs++
		ans = map[string]any{"job": map[string]string{"id": fmt.Sprintf("j%d", f.jobs)}}
	}
	if out != nil && ans != nil {
		b, _ := json.Marshal(ans)
		return json.Unmarshal(b, out)
	}
	return nil
}

func (f *fakeExec) WaitJob(_ context.Context, env, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "wait "+env+" "+id)
	if f.failJobs[id] {
		return errors.New("job failed")
	}
	return nil
}

func (f *fakeExec) Notify(_ context.Context, procedure, title, _, severity string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notified = append(f.notified, procedure+": "+title+" ("+severity+")")
}

func (f *fakeExec) Request(_ context.Context, method, path string, body any) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "script "+method+" "+path)
	if body != nil {
		b, _ := json.Marshal(body)
		f.bodies["script "+method+" "+path] = string(b)
	}
	switch {
	case f.failCall[path]:
		return nil, errors.New("403: may not")
	case method == "GET" && strings.HasSuffix(path, "/stacks"):
		return map[string]any{"stacks": []any{map[string]any{"name": "web"}, map[string]any{"name": "db"}}}, nil
	case method == "POST":
		f.jobs++
		return map[string]any{"job": map[string]any{"id": fmt.Sprintf("j%d", f.jobs), "environment": "edge"}}, nil
	}
	return map[string]any{}, nil
}

func (f *fakeExec) has(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, call)
}

func newExec() *fakeExec {
	return &fakeExec{bodies: map[string]string{}, failJobs: map[string]bool{}, failCall: map[string]bool{}}
}

func TestRun(t *testing.T) {
	f := newExec()
	p := Procedure{Name: "release", Stages: []Stage{
		{Name: "Build", Steps: []Step{
			{Kind: KindImagePull, Environment: "local", Reference: "redis:7"},
			{Kind: KindImageBuild, Environment: "local", Build: json.RawMessage(`{"source":"git","url":"https://x/y.git","tags":["app:1"]}`)},
		}},
		{Name: "Deploy", Steps: []Step{
			{Kind: KindStack, Group: 7, Target: "web-*", Action: "redeploy"},
			{Kind: KindContainer, Environment: "local", Target: "cache", Action: "restart"},
			{Kind: KindContainer, Environment: "local", Target: "proxy", Action: "redeploy", Namespace: "k8s.io"},
			{Kind: KindStack, Environment: "local", Target: "db", Action: "git-pull", Disabled: true},
		}},
		{Steps: []Step{{Kind: KindHostScript, Environment: "local", Script: "df -h", Timeout: 60}}},
		{Steps: []Step{{Kind: KindNotify, Title: "Released", Severity: "info"}}},
	}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := (&Runner{Procedure: p, Exec: f}).Run(context.Background(), &out); err != nil {
		t.Fatalf("run: %v\n%s", err, out.String())
	}
	for _, want := range []string{
		"POST /api/v1/environments/local/images/pull",
		"POST /api/v1/environments/local/images/build",
		"GET /api/v1/environments/a/stacks", "GET /api/v1/environments/b/stacks",
		"POST /api/v1/environments/a/stacks/web-1/up", "POST /api/v1/environments/b/stacks/web-2/up",
		"POST /api/v1/environments/local/containers/c1/restart",
		"GET /api/v1/environments/local/containers/c2/spec?namespace=k8s.io",
		"POST /api/v1/environments/local/containers/c2/recreate?namespace=k8s.io",
		"POST /api/v1/environments/local/host/script",
	} {
		if !f.has(want) {
			t.Errorf("missing call %q in %v", want, f.calls)
		}
	}
	if f.has("POST /api/v1/environments/a/stacks/db/up") || f.has("POST /api/v1/environments/local/stacks/db/git/pull") {
		t.Errorf("unmatched or disabled targets ran: %v", f.calls)
	}
	if b := f.bodies["POST /api/v1/environments/a/stacks/web-1/up"]; b != `{"pull":true}` {
		t.Errorf("redeploy body %s", b)
	}
	if b := f.bodies["POST /api/v1/environments/local/containers/c2/recreate?namespace=k8s.io"]; !strings.Contains(b, `"pull":true`) || !strings.Contains(b, "redis:7") {
		t.Errorf("recreate body %s", b)
	}
	if b := f.bodies["POST /api/v1/environments/local/host/script"]; b != `{"script":"df -h","timeout":60}` {
		t.Errorf("script body %s", b)
	}
	if len(f.notified) != 1 || f.notified[0] != "release: Released (info)" {
		t.Errorf("notified %v", f.notified)
	}
	// Every job was waited for: pull, build, 4 stack ups, recreate and script.
	waits := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "wait ") {
			waits++
		}
	}
	if waits != 8 {
		t.Errorf("waits = %d: %v", waits, f.calls)
	}
}

func TestRunStopsOnFailure(t *testing.T) {
	f := newExec()
	f.failJobs["j1"] = true
	p := Procedure{Name: "p", Stages: []Stage{
		{Steps: []Step{{Kind: KindImagePull, Environment: "local", Reference: "x"}}},
		{Steps: []Step{{Kind: KindNotify, Title: "never"}}},
	}}
	var out strings.Builder
	err := (&Runner{Procedure: p, Exec: f}).Run(context.Background(), &out)
	if err == nil || !strings.Contains(err.Error(), "Stage 1 failed") || len(f.notified) != 0 {
		t.Errorf("run = %v, notified %v\n%s", err, f.notified, out.String())
	}

	// ContinueOnError goes on, and the run still fails at the end.
	f = newExec()
	f.failCall["/api/v1/environments/local/images/pull"] = true
	p.Stages[0].Steps[0].ContinueOnError = true
	err = (&Runner{Procedure: p, Exec: f}).Run(context.Background(), &out)
	if err == nil || !strings.Contains(err.Error(), "1 step(s) failed") || len(f.notified) != 1 {
		t.Errorf("run = %v, notified %v", err, f.notified)
	}
}

func TestValidate(t *testing.T) {
	good := Step{Kind: KindStack, Environment: "local", Target: "web", Action: "up"}
	for name, s := range map[string]Step{
		"no where":       {Kind: KindStack, Target: "web", Action: "up"},
		"both":           {Kind: KindStack, Environment: "local", Group: 1, Target: "web", Action: "up"},
		"bad action":     {Kind: KindStack, Environment: "local", Target: "web", Action: "explode"},
		"bad pattern":    {Kind: KindStack, Environment: "local", Target: "web[", Action: "up"},
		"no reference":   {Kind: KindImagePull, Environment: "local"},
		"archive build":  {Kind: KindImageBuild, Environment: "local", Build: json.RawMessage(`{"source":"archive"}`)},
		"empty script":   {Kind: KindHostScript, Environment: "local"},
		"bad severity":   {Kind: KindNotify, Title: "x", Severity: "loud"},
		"unknown kind":   {Kind: "reboot", Environment: "local"},
		"container none": {Kind: KindContainer, Environment: "local", Action: "start"},
	} {
		p := Procedure{Name: "p", Stages: []Stage{{Steps: []Step{s}}}}
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, p := range map[string]Procedure{
		"no name":   {Stages: []Stage{{Steps: []Step{good}}}},
		"no stages": {Name: "p"},
		"no steps":  {Name: "p", Stages: []Stage{{}}},
	} {
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := Procedure{Name: " p ", Stages: []Stage{{Steps: []Step{good, {Kind: KindNotify, Title: "t", Environment: "x"}}}}}
	if err := p.Validate(); err != nil || p.Name != "p" || p.Stages[0].Steps[1].Severity != "info" || p.Stages[0].Steps[1].Environment != "" {
		t.Errorf("normalized %+v %v", p, err)
	}
}

func TestPermissions(t *testing.T) {
	p := Procedure{Stages: []Stage{
		{Steps: []Step{{Kind: KindStack}, {Kind: KindContainer, Action: "redeploy"}, {Kind: KindNotify}}},
		{Disabled: true, Steps: []Step{{Kind: KindHostScript}}},
		{Steps: []Step{{Kind: KindImagePull, Disabled: true}}},
	}}
	want := []authz.Action{authz.ProceduresRun, authz.StacksRead, authz.StacksDeploy, authz.ContainersRead, authz.ContainersWrite}
	if got := p.Permissions(); !slices.Equal(got, want) {
		t.Errorf("permissions = %v", got)
	}
	missing := p.Missing(func(a authz.Action) bool { return a != authz.ContainersWrite })
	if !slices.Equal(missing, []authz.Action{authz.ContainersWrite}) {
		t.Errorf("missing = %v", missing)
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		target, name string
		want         bool
	}{{"web", "web", true}, {"web", "web-1", false}, {"web-*", "web-1", true}, {"web-?", "web-12", false}, {"*", "x", true}} {
		if Match(c.target, c.name) != c.want {
			t.Errorf("Match(%q, %q) != %v", c.target, c.name, c.want)
		}
	}
}

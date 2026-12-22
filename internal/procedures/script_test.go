// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package procedures

import (
	"context"
	"strings"
	"testing"
	"time"
)

func runScriptStep(t *testing.T, f *fakeExec, src string, timeout int) (string, error) {
	t.Helper()
	p := Procedure{Name: "ops", Stages: []Stage{{Steps: []Step{{Kind: KindScript, Script: src, Timeout: timeout}}}}}
	if err := p.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	var out strings.Builder
	err := (&Runner{Procedure: p, Exec: f}).Run(context.Background(), &out)
	return out.String(), err
}

// TestScript: a script calls the API, waits for jobs, logs, and fails with what it threw.
func TestScript(t *testing.T) {
	f := newExec()
	out, err := runScriptStep(t, f, `
		const list = nerdui.get("environments/edge/stacks");
		for (const s of list.stacks.filter(s => s.name !== "db")) {
			const started = nerdui.post("environments/edge/stacks/" + s.name + "/up", { pull: true });
			nerdui.wait(started);
			console.log("redeployed", s.name, { job: started.job.id });
		}
		nerdui.run("POST", "/api/v1/environments/edge/images/pull", { reference: "nginx" });
		log(procedure.name);
	`, 0)
	if err != nil {
		t.Fatalf("script: %v\n%s", err, out)
	}
	for _, want := range []string{
		"script GET /api/v1/environments/edge/stacks",
		"script POST /api/v1/environments/edge/stacks/web/up",
		"wait edge j1",
		"script POST /api/v1/environments/edge/images/pull",
		"wait edge j2",
	} {
		if !f.has(want) {
			t.Errorf("missing %q in %v", want, f.calls)
		}
	}
	if f.has("script POST /api/v1/environments/edge/stacks/db/up") {
		t.Errorf("db was deployed: %v", f.calls)
	}
	if b := f.bodies["script POST /api/v1/environments/edge/stacks/web/up"]; b != `{"pull":true}` {
		t.Errorf("body %s", b)
	}
	if !strings.Contains(out, `redeployed web {"job":"j1"}`) || !strings.Contains(out, "   ops") {
		t.Errorf("output %q", out)
	}

	// API errors can be caught; uncaught ones fail the step.
	f = newExec()
	f.failCall["/api/v1/environments/edge/stacks"] = true
	if out, err := runScriptStep(t, f, `try { nerdui.get("environments/edge/stacks") } catch (e) { log("caught: " + e.message) }`, 0); err != nil ||
		!strings.Contains(out, "caught: 403: may not") {
		t.Errorf("caught = %v %q", err, out)
	}
	if out, err := runScriptStep(t, f, `throw new Error("nothing to do")`, 0); err == nil || !strings.Contains(out, "script failed: Error: nothing to do") {
		t.Errorf("thrown = %v %q", err, out)
	}
	// Failed jobs throw.
	f.failJobs["j1"] = true
	if out, err := runScriptStep(t, f, `nerdui.wait(nerdui.post("environments/edge/images/pull", {reference: "x"}))`, 0); err == nil ||
		!strings.Contains(out, "job failed") {
		t.Errorf("failed job = %v %q", err, out)
	}
}

func TestScriptTimeout(t *testing.T) {
	start := time.Now()
	out, err := runScriptStep(t, newExec(), `while (true) {}`, 1)
	if err == nil || !strings.Contains(out, "longer than 1s") || time.Since(start) > 10*time.Second {
		t.Errorf("endless script = %v %q after %s", err, out, time.Since(start))
	}
	_, err = runScriptStep(t, newExec(), `nerdui.sleep(60000)`, 1)
	if err == nil {
		t.Error("sleep past the timeout succeeded")
	}
}

func TestScriptSyntax(t *testing.T) {
	p := Procedure{Name: "p", Stages: []Stage{{Steps: []Step{{Kind: KindScript, Script: "nerdui.get("}}}}}
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "syntax") {
		t.Errorf("validate = %v", err)
	}
	p.Stages[0].Steps[0] = Step{Kind: KindScript, Script: "log(1)", Environment: "x", Namespace: "y"}
	if err := p.Validate(); err != nil || p.Stages[0].Steps[0].Environment != "" {
		t.Errorf("validate = %v %+v", err, p.Stages[0].Steps[0])
	}
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package procedures

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// Action scripts (#84, ADR-0082): a script step runs JavaScript (ES5.1 with much of ES2015+,
// interpreted by goja) with a client of the API acting as the run's user. Every call is checked
// against that user's permissions; administration is never allowed.

const (
	// DefaultScriptTimeout bounds a script step without its own timeout.
	DefaultScriptTimeout = 10 * time.Minute
	// maxScriptLog bounds the output of one log call.
	maxScriptLog = 64 << 10
)

// ScriptError is an error a script threw or that ended it.
type ScriptError struct{ Message string }

func (e *ScriptError) Error() string { return e.Message }

// CompileScript checks a script's syntax.
func CompileScript(src string) error {
	_, err := goja.Compile("script.js", src, false)
	if err != nil {
		return fmt.Errorf("syntax: %w", err)
	}
	return nil
}

// apiPath makes a script's path absolute: relative paths are under /api/v1.
func apiPath(p string) string {
	if strings.HasPrefix(p, "/api/") {
		return p
	}
	return "/api/v1/" + strings.TrimPrefix(p, "/")
}

// runScript runs a script step.
func (r *Runner) runScript(ctx context.Context, s Step) error {
	timeout := DefaultScriptTimeout
	if s.Timeout > 0 {
		timeout = time.Duration(s.Timeout) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()

	// throw turns a Go error into a JavaScript exception the script can catch.
	throw := func(err error) { panic(vm.NewGoError(err)) }
	logf := func(call goja.FunctionCall) goja.Value {
		parts := make([]string, len(call.Arguments))
		for i, a := range call.Arguments {
			if o, ok := a.(*goja.Object); ok && o.ClassName() != "Error" && o.ClassName() != "Function" {
				if b, err := o.MarshalJSON(); err == nil {
					parts[i] = string(b)
					continue
				}
			}
			parts[i] = a.String()
		}
		line := strings.Join(parts, " ")
		if len(line) > maxScriptLog {
			line = line[:maxScriptLog] + "…"
		}
		for _, l := range strings.Split(line, "\n") {
			r.logf("   %s", l)
		}
		return goja.Undefined()
	}
	request := func(method string) func(path string, body goja.Value) goja.Value {
		return func(path string, body goja.Value) goja.Value {
			var b any
			if body != nil && !goja.IsUndefined(body) && !goja.IsNull(body) {
				b = body.Export()
			}
			out, err := r.Exec.Request(ctx, method, apiPath(path), b)
			if err != nil {
				throw(err)
			}
			return vm.ToValue(out)
		}
	}
	wait := func(job goja.Value) goja.Value {
		var id, env string
		switch v := job.Export().(type) {
		case string:
			id = v
		case map[string]any:
			if inner, ok := v["job"].(map[string]any); ok {
				v = inner
			}
			id, _ = v["id"].(string)
			env, _ = v["environment"].(string)
		}
		if id == "" {
			throw(errors.New("wait: a job or job ID is required"))
		}
		if env == "" {
			env = "local"
		}
		if err := r.Exec.WaitJob(ctx, env, id); err != nil {
			throw(err)
		}
		return goja.Undefined()
	}
	api := vm.NewObject()
	for name, fn := range map[string]any{
		"get": request("GET"), "post": request("POST"), "put": request("PUT"),
		"patch": request("PATCH"), "delete": request("DELETE"), "wait": wait,
		// run starts an operation and waits for the job it started.
		"run": func(method, path string, body goja.Value) goja.Value {
			out := request(strings.ToUpper(method))(path, body)
			wait(out)
			return out
		},
		"sleep": func(ms int64) {
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
			case <-ctx.Done():
				throw(ctx.Err())
			}
		},
	} {
		_ = api.Set(name, fn)
	}
	console := vm.NewObject()
	for _, name := range []string{"log", "info", "warn", "error"} {
		_ = console.Set(name, logf)
	}
	_ = vm.Set("nerdui", api)
	_ = vm.Set("console", console)
	_ = vm.Set("log", logf)
	_ = vm.Set("procedure", map[string]any{"name": r.Procedure.Name})

	_, err := vm.RunScript("script.js", s.Script)
	if err == nil {
		return nil
	}
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &ScriptError{Message: fmt.Sprintf("the script ran longer than %s", timeout)}
		}
		return ctx.Err()
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return &ScriptError{Message: ex.Error()}
	}
	return err
}

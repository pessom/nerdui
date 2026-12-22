// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/authz"
)

// Action scripts (#84, ADR-0082) call the API through their own in-process router, whose guard
// allows only the actions of the run's user, without administration.

// ScriptLocal returns an in-process API like Handler.Local that allows only what allow allows;
// the server sets it.
type ScriptLocal func(allow func(authz.Action) bool) http.Handler

// scriptForbidden are actions scripts never get: they configure nerdui itself.
var scriptForbidden = []authz.Action{
	authz.UsersRead, authz.UsersWrite, authz.SettingsWrite, authz.EnvironmentsWrite, authz.AuditRead,
}

// ScriptAllowed limits a user's permissions to what scripts may use.
func ScriptAllowed(allowed func(authz.Action) bool) func(authz.Action) bool {
	return func(a authz.Action) bool { return !slices.Contains(scriptForbidden, a) && allowed(a) }
}

type scriptScopeKey struct{}

// WithScriptScope marks a script's request with what it may do: checks inside handlers (such as
// host:exec) use it instead of the caller's role.
func WithScriptScope(ctx context.Context, allow func(authz.Action) bool) context.Context {
	return context.WithValue(ctx, scriptScopeKey{}, allow)
}

func scriptScope(ctx context.Context) (func(authz.Action) bool, bool) {
	allow, ok := ctx.Value(scriptScopeKey{}).(func(authz.Action) bool)
	return allow, ok
}

// Request is a script's call of the API: through the script's router, as the run's user.
func (e *procedureExec) Request(ctx context.Context, method, path string, body any) (any, error) {
	e.mu.Lock()
	if e.script == nil {
		if e.op.h.ScriptLocal == nil || e.allowed == nil {
			e.mu.Unlock()
			return nil, fmt.Errorf("%w: scripts are not available", errdefs.ErrNotImplemented)
		}
		e.script = &groupOp{
			h: e.op.h, userID: e.op.userID, user: e.op.user, out: e.op.out,
			local: e.op.h.ScriptLocal(ScriptAllowed(e.allowed)),
		}
	}
	op := e.script
	e.mu.Unlock()
	if !strings.HasPrefix(path, "/api/v1/") {
		return nil, fmt.Errorf("%w: only /api/v1 is available to scripts", errdefs.ErrInvalidArgument)
	}
	var out any
	code, err := op.call(ctx, strings.ToUpper(method), path, body, &out)
	if err != nil {
		var perm errPermanent
		if errors.As(err, &perm) || code >= 400 {
			return nil, fmt.Errorf("%s %s: %d: %w", method, path, code, err)
		}
		return nil, err
	}
	return out, nil
}

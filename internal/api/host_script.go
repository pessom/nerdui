// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/hostshell"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/scheduler"
)

// HostScriptRequest runs a script on the host once (#105, ADR-0071).
type HostScriptRequest struct {
	Script string `json:"script"`
	// Timeout in seconds; 0 is an hour.
	Timeout int `json:"timeout"`
}

func (req *HostScriptRequest) normalize() error {
	if strings.TrimSpace(req.Script) == "" || len(req.Script) > scheduler.MaxScript || !utf8.ValidString(req.Script) {
		return fmt.Errorf("%w: the script must be UTF-8 text of 1 byte to %d KiB", errdefs.ErrInvalidArgument, scheduler.MaxScript>>10)
	}
	if req.Timeout == 0 {
		req.Timeout = scheduler.DefaultScriptTimeout
	}
	if req.Timeout < 1 || req.Timeout > scheduler.MaxScriptTimeout {
		return fmt.Errorf("%w: timeout must be 1 to %d seconds", errdefs.ErrInvalidArgument, scheduler.MaxScriptTimeout)
	}
	return nil
}

// runHostScript runs a script on the host as root, as a job (#105, ADR-0071):
//
//	POST /api/v1/environments/{env}/host/script  {"script", "timeout"}
//
// The host decides with --enable-host-shell, like its shell (ADR-0065); a remote host's runs
// on its agent.
func (h *Handler) runHostScript(w http.ResponseWriter, r *http.Request) {
	if !h.HostShell {
		httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden,
			"scripts on the host are off: start nerdui on the host with --enable-host-shell")
		return
	}
	// On an agent, the server says whether the user has host:exec.
	if !h.scriptsAllowed(w, r) {
		return
	}
	var req HostScriptRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if err := req.normalize(); err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	env, user := EnvFrom(r.Context()), principalName(r)
	timeout := time.Duration(req.Timeout) * time.Second
	job, err := h.Jobs.Start(jobs.Spec{
		Kind: "host.script", Title: "Run a script on the host", Environment: env.ID,
		Action: string(authz.HostExec), User: user,
	}, func(ctx context.Context, out *jobs.Output) error {
		return scheduler.RunHostScript(ctx, h.runScript(), req.Script, timeout, out)
	})
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	h.log().Info("host script started", "environment", env.ID, "user", user, "job", job.ID)
	httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job})
}

func (h *Handler) runScript() func(context.Context, string, io.Writer) (int, error) {
	if h.RunScript != nil {
		return h.RunScript
	}
	return hostshell.RunScript
}

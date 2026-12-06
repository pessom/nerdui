// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"io"
	"net/http"
	"strconv"

	"github.com/pessom/nerdui/internal/hostshell"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/runtime"
)

// GET /api/v1/environments/{env}/host/shell?cols=&rows= (WebSocket, #67, ADR-0065): a root
// shell on the host nerdui runs on, with the terminal protocol of containers. Needs host:exec
// and --enable-host-shell on that host; the session is audited when it opens.
func (h *Handler) hostShell(w http.ResponseWriter, r *http.Request) {
	if !h.HostShell {
		httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden,
			"the host shell is off on this host: start nerdui with --enable-host-shell to allow it")
		return
	}
	var size hostshell.TermSize
	if n, err := strconv.ParseUint(r.URL.Query().Get("cols"), 10, 16); err == nil {
		size.Cols = uint16(n)
	}
	if n, err := strconv.ParseUint(r.URL.Query().Get("rows"), 10, 16); err == nil {
		size.Rows = uint16(n)
	}
	logger := h.log().With("user", principalName(r), "environment", EnvFrom(r.Context()).ID, "host_shell", true)
	h.terminalSession(w, r, logger, func(ctx context.Context, stdin io.Reader, out io.Writer, resize <-chan runtime.TermSize) (int, error) {
		sizes := make(chan hostshell.TermSize, 4)
		go func() {
			defer close(sizes)
			for {
				select {
				case s, ok := <-resize:
					if !ok {
						return
					}
					select {
					case sizes <- hostshell.TermSize{Cols: s.Cols, Rows: s.Rows}:
					default:
					}
				case <-ctx.Done():
					return
				}
			}
		}()
		return hostshell.Run(ctx, size, stdin, out, sizes)
	})
}

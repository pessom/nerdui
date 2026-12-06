// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/httpjson"
)

// GET /api/v1/environments/{env}/stacks/{name}/graph?namespace=: how the stack's services
// relate (#32): dependencies, networks and volumes, as compose-go loads the project.
func (h *Handler) getStackGraph(w http.ResponseWriter, r *http.Request) {
	ns, err := Namespace(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	def, err := h.findStack(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	if def.File == "" {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: stack %q has no compose file", errdefs.ErrFailedPrecondition, def.Name))
		return
	}
	g, err := EnvFrom(r.Context()).Runtime.Compose().Graph(r.Context(), ns, def.Name, def.Dir, filepath.Join(def.Dir, def.File))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, g)
}

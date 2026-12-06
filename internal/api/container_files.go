// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/runtime"
)

// Files inside a running container (#21, ADR-0064). Reading and writing a container's files
// gives what a shell in it gives, so they need the terminal's permission and are turned off
// with it (--disable-exec).
func (h *Handler) containerFileRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/containers/{id}/files", g.Protect(authz.ContainersExec, h.listContainerFiles))
	r.Method(http.MethodGet, "/containers/{id}/files/preview", g.Protect(authz.ContainersExec, h.previewContainerFile))
	r.Method(http.MethodGet, "/containers/{id}/files/download", g.Protect(authz.ContainersExec, h.downloadContainerFile))
	r.Method(http.MethodPost, "/containers/{id}/files/upload", g.Protect(authz.ContainersExec, h.uploadContainerFiles))
}

// containerFiles returns the file access of the request's container, or answers why not.
func (h *Handler) containerFiles(w http.ResponseWriter, r *http.Request) (runtime.ContainerFiles, string, bool) {
	if h.ExecDisabled {
		httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden,
			"access inside containers is disabled on this server (--disable-exec)")
		return nil, "", false
	}
	ns, err := Namespace(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return nil, "", false
	}
	return EnvFrom(r.Context()).Runtime.Containers().Files(), ns, true
}

// GET /api/v1/environments/{env}/containers/{id}/files?namespace=&path=/
func (h *Handler) listContainerFiles(w http.ResponseWriter, r *http.Request) {
	files, ns, ok := h.containerFiles(w, r)
	if !ok {
		return
	}
	entries, truncated, err := files.List(r.Context(), ns, chi.URLParam(r, "id"), r.URL.Query().Get("path"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"entries": entries, "truncated": truncated})
}

// GET /api/v1/environments/{env}/containers/{id}/files/preview?namespace=&path=
func (h *Handler) previewContainerFile(w http.ResponseWriter, r *http.Request) {
	files, ns, ok := h.containerFiles(w, r)
	if !ok {
		return
	}
	f, err := files.Preview(r.Context(), ns, chi.URLParam(r, "id"), r.URL.Query().Get("path"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, f)
}

// GET /api/v1/environments/{env}/containers/{id}/files/download?namespace=&path=
// A file as is, a directory as a .tar.gz archive.
func (h *Handler) downloadContainerFile(w http.ResponseWriter, r *http.Request) {
	files, ns, ok := h.containerFiles(w, r)
	if !ok {
		return
	}
	d, err := files.Download(r.Context(), ns, chi.URLParam(r, "id"), r.URL.Query().Get("path"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	defer d.Close() //nolint:errcheck // read-only
	ct := "application/octet-stream"
	if d.Size < 0 {
		ct = "application/gzip"
	} else {
		w.Header().Set("Content-Length", strconv.FormatInt(d.Size, 10))
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	w.Header().Set("Cache-Control", "no-store")
	if err := d.Write(w); err != nil {
		h.log().Warn("download from container", "container", chi.URLParam(r, "id"), "error", fmt.Sprint(err))
		panic(http.ErrAbortHandler)
	}
}

// UploadedFile is a file written into a container.
type UploadedFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// POST /api/v1/environments/{env}/containers/{id}/files/upload?namespace=&path=/dir
// multipart/form-data with one or more "file" parts; each replaces a regular file of its name.
func (h *Handler) uploadContainerFiles(w http.ResponseWriter, r *http.Request) {
	files, ns, ok := h.containerFiles(w, r)
	if !ok {
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "expected multipart/form-data with file parts")
		return
	}
	dir := r.URL.Query().Get("path")
	var done []UploadedFile
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "invalid multipart body")
			return
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		n, err := files.Upload(r.Context(), ns, chi.URLParam(r, "id"), dir, part.FileName(), part)
		_ = part.Close()
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		done = append(done, UploadedFile{Name: part.FileName(), Size: n})
	}
	if len(done) == 0 {
		httpjson.WriteErr(w, r, h.Logger, fmt.Errorf("%w: no file part", errdefs.ErrInvalidArgument))
		return
	}
	h.log().Info("files uploaded into a container", "container", chi.URLParam(r, "id"), "dir", dir,
		"files", len(done), "user", principalName(r))
	httpjson.Write(w, http.StatusOK, map[string]any{"files": done})
}

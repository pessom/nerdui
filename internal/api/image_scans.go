// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strconv"

	"github.com/containerd/errdefs"
	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/scans"
)

// Vulnerability scans of images (#48, ADR-0067). Results are read in read-only mode too;
// scanning runs the scanner with nerdctl and needs a writable environment.
func (h *Handler) imageScanRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/images/scans", g.Protect(authz.ImagesRead, h.listImageScans))
	r.Method(http.MethodGet, "/images/scans/{id}", g.Protect(authz.ImagesRead, h.getImageScan))
	r.Method(http.MethodGet, "/images/scans/{id}/export", g.Protect(authz.ImagesRead, h.exportImageScan))
}

// imageScanRunRoutes are under the writable group.
func (h *Handler) imageScanRunRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodPost, "/images/scan", g.Protect(authz.ImagesWrite, h.scanImage))
	r.Method(http.MethodPost, "/images/scan-all", g.Protect(authz.ImagesWrite, h.scanAllImages))
}

func (h *Handler) scansOrFail(w http.ResponseWriter) bool {
	if h.Scans == nil {
		httpjson.WriteError(w, http.StatusNotImplemented, httpjson.CodeUnavailable, "image scans are not available")
		return false
	}
	return true
}

// GET /api/v1/environments/{env}/images/scans?namespace=&image=: newest first.
func (h *Handler) listImageScans(w http.ResponseWriter, r *http.Request) {
	if !h.scansOrFail(w) {
		return
	}
	ns, err := Namespace(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	list, err := h.Scans.List(r.Context(), ns, r.URL.Query().Get("image"))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"scans": list})
}

func (h *Handler) scanByID(w http.ResponseWriter, r *http.Request) (scans.Scan, bool) {
	if !h.scansOrFail(w) {
		return scans.Scan{}, false
	}
	ns, err := Namespace(r)
	if err == nil {
		var id int64
		if id, err = strconv.ParseInt(chi.URLParam(r, "id"), 10, 64); err != nil {
			err = fmt.Errorf("%w: scan %q not found", errdefs.ErrNotFound, chi.URLParam(r, "id"))
		} else {
			var sc scans.Scan
			if sc, err = h.Scans.Get(r.Context(), ns, id); err == nil {
				return sc, true
			}
		}
	}
	httpjson.WriteErr(w, r, h.Logger, err)
	return scans.Scan{}, false
}

// GET /api/v1/environments/{env}/images/scans/{id}?namespace=: with findings.
func (h *Handler) getImageScan(w http.ResponseWriter, r *http.Request) {
	if sc, ok := h.scanByID(w, r); ok {
		httpjson.Write(w, http.StatusOK, sc)
	}
}

// GET /api/v1/environments/{env}/images/scans/{id}/export?namespace=&format=csv|json
func (h *Handler) exportImageScan(w http.ResponseWriter, r *http.Request) {
	sc, ok := h.scanByID(w, r)
	if !ok {
		return
	}
	format := r.URL.Query().Get("format")
	name := fmt.Sprintf("scan-%d.%s", sc.ID, format)
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	case "json":
		w.Header().Set("Content-Type", "application/json")
	default:
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "format must be csv or json")
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if format == "csv" {
		_ = scans.WriteCSV(w, sc)
		return
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(sc)
}

// ScanRequest names the image to scan.
type ScanRequest struct {
	Image string `json:"image"`
}

// POST /api/v1/environments/{env}/images/scan?namespace=  {"image"}: 202 with the job.
func (h *Handler) scanImage(w http.ResponseWriter, r *http.Request) {
	if !h.scansOrFail(w) {
		return
	}
	ns, err := Namespace(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	var in ScanRequest
	if !httpjson.Decode(w, r, &in) {
		return
	}
	if in.Image == "" {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "image is required")
		return
	}
	job, err := h.Scans.Start(EnvFrom(r.Context()), ns, in.Image, principalName(r))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job})
}

// POST /api/v1/environments/{env}/images/scan-all?namespace=: 202 with the job.
func (h *Handler) scanAllImages(w http.ResponseWriter, r *http.Request) {
	if !h.scansOrFail(w) {
		return
	}
	ns, err := Namespace(r)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	job, err := h.Scans.StartAll(EnvFrom(r.Context()), ns, principalName(r))
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	httpjson.Write(w, http.StatusAccepted, map[string]any{"job": job})
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/httpjson"
)

// devicePublicRoutes are the client's side of device sign-in (#88): no session.
func (s *Service) devicePublicRoutes(r chi.Router) {
	r.Method(http.MethodPost, "/auth/device", authz.Public(s.handleStartDevice))
	r.Method(http.MethodPost, "/auth/device/token", authz.Public(s.handlePollDevice))
}

// deviceSessionRoutes are the approving user's side: a password session, as for API keys.
func (s *Service) deviceSessionRoutes(r chi.Router, g *authz.Guard) {
	r.Method(http.MethodGet, "/auth/device/{code}", g.Protect(authz.SessionSelf, s.handleGetDevice))
	r.Method(http.MethodPost, "/auth/device/{code}/approve", g.Protect(authz.SessionSelf, s.handleApproveDevice(g)))
	r.Method(http.MethodPost, "/auth/device/{code}/deny", g.Protect(authz.SessionSelf, s.handleDenyDevice))
}

func remoteIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// POST /api/v1/auth/device
func (s *Service) handleStartDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Client string `json:"client"`
		Host   string `json:"host"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	codes, err := s.StartDevice(req.Client, req.Host, remoteIP(r))
	var rl *RateLimitedError
	switch {
	case errors.As(err, &rl):
		httpjson.WriteRateLimited(w, rl.RetryAfter)
		return
	case err != nil:
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "client is required")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpjson.Write(w, http.StatusOK, codes)
}

// POST /api/v1/auth/device/token
func (s *Service) handlePollDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"deviceCode"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	key, err := s.PollDevice(req.DeviceCode)
	if err != nil {
		msg := map[error]string{
			ErrDevicePending:  "waiting for the user to approve the code",
			ErrDeviceSlowDown: "polling too often",
			ErrDeviceExpired:  "the code expired; start again",
			ErrDeviceDenied:   "the user refused the sign-in",
		}[err]
		httpjson.WriteError(w, http.StatusBadRequest, err.Error(), msg)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpjson.Write(w, http.StatusOK, map[string]string{"key": key})
}

func (s *Service) writeDeviceError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrDeviceNotFound) {
		httpjson.WriteError(w, http.StatusNotFound, httpjson.CodeNotFound, err.Error())
		return
	}
	s.writeKeyError(w, err)
}

// GET /api/v1/auth/device/{code}
func (s *Service) handleGetDevice(w http.ResponseWriter, r *http.Request) {
	if _, ok := passwordSession(w, r); !ok {
		return
	}
	d, err := s.Device(chi.URLParam(r, "code"))
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	httpjson.Write(w, http.StatusOK, d)
}

// POST /api/v1/auth/device/{code}/approve
func (s *Service) handleApproveDevice(g *authz.Guard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := passwordSession(w, r)
		if !ok {
			return
		}
		var req struct {
			ReadOnly    bool       `json:"readOnly"`
			ExpiresAt   *time.Time `json:"expiresAt"`
			Permissions []string   `json:"permissions"`
		}
		if !httpjson.Decode(w, r, &req) {
			return
		}
		for _, perm := range req.Permissions {
			if a := authz.Action(perm); authz.Known(a) && !g.Allowed(r, a) {
				httpjson.WriteError(w, http.StatusForbidden, httpjson.CodeForbidden,
					fmt.Sprintf("you may not %s, so your API keys may not either", a))
				return
			}
		}
		k, err := s.ApproveDevice(r.Context(), p.User.ID, chi.URLParam(r, "code"), KeyOptions{
			ReadOnly: req.ReadOnly, ExpiresAt: req.ExpiresAt, Permissions: req.Permissions,
		})
		s.audit(r, "auth:device-approve", p.User.Username, err)
		if err != nil {
			s.writeDeviceError(w, err)
			return
		}
		httpjson.Write(w, http.StatusCreated, k)
	}
}

// POST /api/v1/auth/device/{code}/deny
func (s *Service) handleDenyDevice(w http.ResponseWriter, r *http.Request) {
	if _, ok := passwordSession(w, r); !ok {
		return
	}
	if err := s.DenyDevice(chi.URLParam(r, "code")); err != nil {
		s.writeDeviceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

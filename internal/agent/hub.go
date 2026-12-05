// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/hashicorp/yamux"

	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/store/db"
)

// handshakeTimeout bounds the challenge and proof exchange.
const handshakeTimeout = 15 * time.Second

// seenInterval is how often a connected agent's last-seen time is stored.
const seenInterval = time.Minute

// Store is what the hub needs from the database.
type Store interface {
	GetEnvironment(ctx context.Context, id string) (db.Environment, error)
	GetEnvironmentByEnrolToken(ctx context.Context, hash string) (db.Environment, error)
	EnrolEnvironment(ctx context.Context, arg db.EnrolEnvironmentParams) (int64, error)
	SetEnvironmentSeen(ctx context.Context, arg db.SetEnvironmentSeenParams) error
}

// Hub keeps the tunnels of connected agents on the server.
type Hub struct {
	Store Store
	// Version is the server's nerdui version, compared with the agents'.
	Version string
	Logger  *slog.Logger
	// Now returns the current time; tests replace it.
	Now func() time.Time
	// Reports receives what agents report about their work (events, job results), with
	// each event's environment set to the agent's.
	Reports func(env string, r Report)

	mu    sync.RWMutex
	conns map[string]*conn
}

type conn struct {
	env     string
	version string
	session *yamux.Session
	proxy   *httputil.ReverseProxy
	client  *http.Client
}

// Status of an agent environment.
type Status struct {
	Online bool
	// Version is the agent's nerdui version while it is connected.
	Version string
	// Compatible is false when the agent runs another nerdui major.minor.
	Compatible bool
}

func (h *Hub) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Hub) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}

// Status reports whether the agent of env is connected.
func (h *Hub) Status(env string) Status {
	h.mu.RLock()
	defer h.mu.RUnlock()
	c, ok := h.conns[env]
	if !ok {
		return Status{}
	}
	return Status{Online: true, Version: c.version, Compatible: Compatible(h.Version, c.version)}
}

// Online lists the environments whose compatible agents are connected.
func (h *Hub) Online() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.conns))
	for env, c := range h.conns {
		if Compatible(h.Version, c.version) {
			out = append(out, env)
		}
	}
	return out
}

// Disconnect closes the tunnel of env, e.g. when the environment is removed.
func (h *Hub) Disconnect(env string) {
	h.mu.Lock()
	c, ok := h.conns[env]
	delete(h.conns, env)
	h.mu.Unlock()
	if ok {
		_ = c.session.Close()
	}
}

// ErrOffline is returned when an environment's agent is not connected.
var ErrOffline = errors.New("agent is not connected")

func (h *Hub) get(env string) (*conn, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	c, ok := h.conns[env]
	if !ok {
		return nil, ErrOffline
	}
	return c, nil
}

// Forward sends r to the agent of env and copies the response, including WebSocket
// upgrades. The caller has authorized the request; user headers carry who made it.
func (h *Hub) Forward(w http.ResponseWriter, r *http.Request, env, userID, user string) {
	c, err := h.get(env)
	if err != nil {
		httpjson.WriteError(w, http.StatusServiceUnavailable, httpjson.CodeUnavailable,
			fmt.Sprintf("environment %q is offline: its agent is not connected", env))
		return
	}
	out := r.Clone(r.Context())
	out.Header.Set(HeaderUser, user)
	out.Header.Set(HeaderUserID, userID)
	c.proxy.ServeHTTP(w, out)
}

// Do sends a request built by the server itself (not a user's) to the agent of env.
func (h *Hub) Do(ctx context.Context, env, method, path string) (*http.Response, error) {
	c, err := h.get(env)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(HeaderUser, "nerdui")
	return c.client.Do(req)
}

// Enrol handles EnrolPath: the token from the enrolment command is exchanged for the
// agent's public key, once.
func (h *Hub) Enrol(w http.ResponseWriter, r *http.Request) {
	var req EnrolRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "invalid request body")
		return
	}
	if len(req.PublicKey) != 32 || req.Token == "" {
		httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "token and an Ed25519 public key are required")
		return
	}
	ctx := r.Context()
	hash := HashToken(req.Token)
	e, err := h.Store.GetEnvironmentByEnrolToken(ctx, hash)
	now := h.now().Unix()
	if errors.Is(err, sql.ErrNoRows) || (err == nil && e.EnrolExpiresAt <= now) {
		h.logger().Warn("agent enrolment refused: unknown or expired token", "remote", r.RemoteAddr)
		httpjson.WriteError(w, http.StatusUnauthorized, httpjson.CodeUnauthenticated,
			"the enrolment token is unknown, used or expired: create a new one on the Environments page")
		return
	}
	if err != nil {
		httpjson.WriteErr(w, r, h.logger(), err)
		return
	}
	n, err := h.Store.EnrolEnvironment(ctx, db.EnrolEnvironmentParams{
		ID: e.ID, PublicKey: req.PublicKey, AgentVersion: req.Version, EnrolTokenHash: hash, Now: now,
	})
	if err != nil {
		httpjson.WriteErr(w, r, h.logger(), err)
		return
	}
	if n == 0 {
		httpjson.WriteError(w, http.StatusUnauthorized, httpjson.CodeUnauthenticated, "the enrolment token was already used")
		return
	}
	// A new key replaces the old agent: close its tunnel.
	h.Disconnect(e.ID)
	h.logger().Info("agent enrolled", "environment", e.ID, "version", req.Version, "remote", r.RemoteAddr)
	httpjson.Write(w, http.StatusOK, EnrolResponse{Environment: e.ID, Name: e.Name, DefaultNamespace: e.DefaultNamespace})
}

// Connect handles ConnectPath: an enrolled agent proves its key and keeps the tunnel open
// until it disconnects.
func (h *Hub) Connect(w http.ResponseWriter, r *http.Request) {
	env := r.URL.Query().Get("environment")
	e, err := h.Store.GetEnvironment(r.Context(), env)
	if err != nil || len(e.PublicKey) == 0 {
		httpjson.WriteError(w, http.StatusUnauthorized, httpjson.CodeUnauthenticated, "unknown or not enrolled environment")
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 24)
	// The request context ends with the server (ADR-0007), which closes the tunnel.
	ctx := r.Context()

	version, err := h.handshake(ctx, ws, e)
	if err != nil {
		h.logger().Warn("agent refused", "environment", env, "remote", r.RemoteAddr, "error", err)
		return
	}
	session, err := yamux.Client(websocket.NetConn(ctx, ws, websocket.MessageBinary), muxConfig())
	if err != nil {
		_ = ws.Close(websocket.StatusInternalError, "tunnel failed")
		return
	}
	c := newConn(env, version, session)
	h.mu.Lock()
	if h.conns == nil {
		h.conns = map[string]*conn{}
	}
	old := h.conns[env]
	h.conns[env] = c
	h.mu.Unlock()
	if old != nil {
		_ = old.session.Close()
	}
	log := h.logger().With("environment", env, "version", version, "remote", r.RemoteAddr)
	if Compatible(h.Version, version) {
		log.Info("agent connected")
	} else {
		log.Warn("agent connected with an incompatible version: upgrade it to the server's version", "server", h.Version)
	}
	h.seen(env, version)
	go h.serveReports(ctx, env, session)

	tick := time.NewTicker(seenInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-session.CloseChan():
			h.mu.Lock()
			if h.conns[env] == c {
				delete(h.conns, env)
			}
			h.mu.Unlock()
			h.seen(env, version)
			log.Info("agent disconnected")
			return
		case <-tick.C:
			h.seen(env, version)
		}
	}
}

func (h *Hub) seen(env, version string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Store.SetEnvironmentSeen(ctx, db.SetEnvironmentSeenParams{ID: env, AgentVersion: version, Now: h.now().Unix()}); err != nil {
		h.logger().Warn("store agent last seen", "environment", env, "error", err)
	}
}

func (h *Hub) handshake(ctx context.Context, ws *websocket.Conn, e db.Environment) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	if err := wsjson.Write(ctx, ws, challenge{Nonce: nonce}); err != nil {
		return "", err
	}
	var p proof
	if err := wsjson.Read(ctx, ws, &p); err != nil {
		return "", err
	}
	if !verifyProof(e.PublicKey, e.ID, nonce, p) {
		_ = wsjson.Write(ctx, ws, verdict{Error: "invalid signature: enrol the agent again"})
		_ = ws.Close(websocket.StatusPolicyViolation, "invalid signature")
		return "", errors.New("invalid signature")
	}
	if err := wsjson.Write(ctx, ws, verdict{OK: true}); err != nil {
		return "", err
	}
	return p.Version, nil
}

func newConn(env, version string, session *yamux.Session) *conn {
	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return session.Open()
		},
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}
	target := &url.URL{Scheme: "http", Host: "agent"}
	return &conn{
		env: env, version: version, session: session,
		client: &http.Client{Transport: transport},
		proxy: &httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				// The agent compares a WebSocket's Origin with Host, as the server would.
				pr.Out.Host = pr.In.Host
				// The server authenticated the request; credentials stay here.
				pr.Out.Header.Del("Cookie")
				pr.Out.Header.Del("Authorization")
			},
			ModifyResponse: func(resp *http.Response) error {
				// The server sets its own security headers.
				for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
					resp.Header.Del(k)
				}
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				httpjson.WriteError(w, http.StatusBadGateway, httpjson.CodeUnavailable,
					fmt.Sprintf("environment %q: agent request failed: %v", env, err))
			},
			FlushInterval: -1,
		},
	}
}

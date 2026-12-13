// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/hashicorp/yamux"

	"github.com/pessom/nerdui/internal/tlsutil"
)

// StateFile is the agent's identity in its data directory.
const StateFile = "agent.json"

// State is what `nerdui agent join` stores and the agent connects with.
type State struct {
	// Server is the server URL including its base path, e.g. https://nerdui.example:9443/nerdui.
	Server string `json:"server"`
	// Fingerprint pins the server's certificate (SHA-256); empty uses the system's CAs.
	Fingerprint      string `json:"fingerprint,omitempty"`
	Environment      string `json:"environment"`
	Name             string `json:"name"`
	DefaultNamespace string `json:"defaultNamespace"`
	// PrivateKey is the Ed25519 seed.
	PrivateKey []byte `json:"privateKey"`
	// PendingKey is a new key prepared during a rotation (ADR-0073), tried when the server
	// refuses PrivateKey.
	PendingKey []byte `json:"pendingKey,omitempty"`
	// ServerKey is the server's identity key (ADR-0073): once known, the server proves it on
	// each connection and its certificate is no longer pinned, so it can change.
	ServerKey []byte `json:"serverKey,omitempty"`

	// dir is the data directory the state was read from or written to.
	dir string
}

// LoadState reads the agent state from dataDir.
func LoadState(dataDir string) (State, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, StateFile)) //nolint:gosec // G304: the data directory is configured by the administrator
	if errors.Is(err, os.ErrNotExist) {
		return State{}, fmt.Errorf("the agent is not enrolled: run `nerdui agent join` with the command from the server's Environments page")
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, fmt.Errorf("read %s: %w", StateFile, err)
	}
	if len(s.PrivateKey) != ed25519.SeedSize || s.Server == "" || s.Environment == "" {
		return State{}, fmt.Errorf("%s is incomplete: enrol the agent again", StateFile)
	}
	s.dir = dataDir
	return s, nil
}

func saveState(dataDir string, s State) error {
	// The file is readable only by nerdui (0600), like the database's secret key.
	b, err := json.MarshalIndent(s, "", "  ") //nolint:gosec // G117: the agent's own key, stored privately
	if err != nil {
		return err
	}
	tmp := filepath.Join(dataDir, StateFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dataDir, StateFile))
}

// JoinOptions are the arguments of `nerdui agent join`.
type JoinOptions struct {
	Server      string
	Token       string
	Fingerprint string
	DataDir     string
	Version     string
}

// Join enrols this host with the server and stores the agent state.
func Join(ctx context.Context, o JoinOptions) (State, error) {
	base, err := serverURL(o.Server)
	if err != nil {
		return State{}, err
	}
	fp := ""
	if o.Fingerprint != "" {
		fp = NormalizeFingerprint(o.Fingerprint)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return State{}, err
	}
	body, _ := json.Marshal(EnrolRequest{Token: o.Token, PublicKey: pub, Version: o.Version})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+EnrolPath, bytes.NewReader(body))
	if err != nil {
		return State{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(fp).Do(req)
	if err != nil {
		return State{}, fmt.Errorf("contact %s: %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return State{}, fmt.Errorf("enrolment refused (%s): %s", resp.Status, errorMessage(data))
	}
	var er EnrolResponse
	if err := json.Unmarshal(data, &er); err != nil {
		return State{}, fmt.Errorf("enrolment: %w", err)
	}
	s := State{
		Server: base, Fingerprint: fp, Environment: er.Environment, Name: er.Name,
		DefaultNamespace: er.DefaultNamespace, PrivateKey: priv.Seed(), dir: o.DataDir,
	}
	if len(er.ServerKey) == ed25519.PublicKeySize && fp != "" {
		// Learned over the pinned connection.
		s.ServerKey = er.ServerKey
	}
	if err := saveState(o.DataDir, s); err != nil {
		return State{}, fmt.Errorf("store the agent state: %w", err)
	}
	return s, nil
}

func errorMessage(body []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	return strings.TrimSpace(string(body))
}

func serverURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("server URL %q: use https://host:port[/base-path]", raw)
	}
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimSuffix(u.String(), "/"), nil
}

// tlsConfig checks the server's certificate: not at all once the server's identity key is
// known (it is checked in the handshake instead), against the pinned fingerprint, or with the
// system's CAs.
func (s State) tlsConfig() *tls.Config {
	if len(s.ServerKey) == ed25519.PublicKeySize {
		return &tls.Config{
			MinVersion: tls.VersionTLS12,
			// The server signs this session's keying material with its identity key.
			InsecureSkipVerify: true, //nolint:gosec // G402: verified by verifyServer in the handshake
		}
	}
	return tlsConfig(s.Fingerprint)
}

// tlsConfig pins the server's certificate when a fingerprint is given.
func tlsConfig(fingerprint string) *tls.Config {
	if fingerprint == "" {
		return &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// The certificate is checked against the pinned fingerprint instead of CAs: nerdui's
		// self-signed certificates have no CA (ADR-0005).
		InsecureSkipVerify: true, //nolint:gosec // G402: verified by VerifyConnection below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server sent no certificate")
			}
			if got := tlsutil.Fingerprint(cs.PeerCertificates[0]); got != fingerprint {
				return fmt.Errorf("the server's certificate fingerprint is %s, expected %s: "+
					"if the certificate was renewed, enrol the agent again", got, fingerprint)
			}
			return nil
		},
	}
}

func httpClient(fingerprint string) *http.Client {
	return clientWith(tlsConfig(fingerprint))
}

func clientWith(c *tls.Config) *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: c, Proxy: http.ProxyFromEnvironment},
	}
}

// Run keeps the tunnel to the server and serves handler over it until ctx ends, reconnecting
// with backoff. handler is nerdui's API in agent mode; outbox, when set, sends the agent's
// reports while the tunnel is up.
func Run(ctx context.Context, s State, version string, handler http.Handler, outbox *Outbox, logger *slog.Logger) error {
	backoff := time.Second
	for {
		// A rotation (ADR-0073) or a learned server key changed the stored state.
		if s.dir != "" {
			if cur, err := LoadState(s.dir); err == nil {
				s = cur
			}
		}
		start := time.Now()
		err := serve(ctx, &s, version, handler, outbox, logger)
		if ctx.Err() != nil {
			return nil
		}
		var refused refusedError
		if errors.As(err, &refused) && refused.key && len(s.PendingKey) == ed25519.SeedSize {
			// The server may have stored the new key of an unfinished rotation: switch to it,
			// keeping the old one in case it did not.
			s.PrivateKey, s.PendingKey = s.PendingKey, s.PrivateKey
			if s.dir != "" {
				_ = saveState(s.dir, s)
			}
			logger.Warn("the server refused the agent's key; trying the key of an unfinished rotation")
			continue
		}
		if errors.As(err, &refused) {
			// A wrong key or removed environment does not fix itself quickly.
			backoff = 5 * time.Minute
		} else if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		logger.Warn("tunnel to the server closed, reconnecting", "server", s.Server, "error", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 5*time.Minute)
	}
}

// refusedError ends a connection the server (or, for its identity, the agent) refused; key is
// set when the agent's key was refused.
type refusedError struct {
	msg string
	key bool
}

func (e refusedError) Error() string { return "refused by the server: " + e.msg }

func serve(ctx context.Context, s *State, version string, handler http.Handler, outbox *Outbox, logger *slog.Logger) error {
	key := ed25519.NewKeyFromSeed(s.PrivateKey)
	u := s.Server + ConnectPath + "?environment=" + url.QueryEscape(s.Environment)
	u = "ws" + strings.TrimPrefix(u, "http")
	dialCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	ws, resp, err := websocket.Dial(dialCtx, u, &websocket.DialOptions{HTTPClient: clientWith(s.tlsConfig())})
	var ekm []byte
	if resp != nil {
		ekm = exportKeyingMaterial(resp.TLS)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return refusedError{msg: "the environment is unknown or the agent is not enrolled"}
		}
		return err
	}
	ws.SetReadLimit(1 << 24)
	var c challenge
	if err := wsjson.Read(dialCtx, ws, &c); err != nil {
		return err
	}
	switch {
	case len(s.ServerKey) > 0:
		// The certificate was not checked: the server must prove its identity on this session
		// before the agent answers.
		if !verifyServer(s.ServerKey, s.Environment, ekm, c) {
			_ = ws.Close(websocket.StatusPolicyViolation, "server identity not proven")
			return refusedError{msg: "the server did not prove its identity (a TLS-terminating proxy in between, or not the enrolled server): enrol the agent again if the server changed"}
		}
	case len(c.ServerKey) > 0 && s.Fingerprint != "" && verifyServer(c.ServerKey, s.Environment, ekm, c):
		// The pinned certificate was checked: remember the server's key, so it can change its
		// certificate later. Agents that trust CAs keep doing so.
		s.ServerKey = c.ServerKey
		if s.dir != "" {
			if err := saveState(s.dir, *s); err != nil {
				logger.Warn("store the server's identity key", "error", err)
			} else {
				logger.Info("learned the server's identity key: its certificate may change from now on")
			}
		}
	}
	p := proof{Version: version, Signature: ed25519.Sign(key, signedMessage(s.Environment, c.Nonce))}
	if ekm != nil {
		p.Bound, p.Signature = true, ed25519.Sign(key, boundMessage(s.Environment, c.Nonce, ekm))
	}
	if err := wsjson.Write(dialCtx, ws, p); err != nil {
		return err
	}
	var v verdict
	if err := wsjson.Read(dialCtx, ws, &v); err != nil {
		return err
	}
	if !v.OK {
		return refusedError{msg: v.Error, key: true}
	}
	session, err := yamux.Server(websocket.NetConn(ctx, ws, websocket.MessageBinary), muxConfig())
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	logger.Info("connected to the server", "server", s.Server, "environment", s.Environment)
	if outbox != nil {
		go outbox.run(ctx, session)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(_ net.Listener) context.Context { return ctx }}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	err = srv.Serve(session)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Keys rotates the agent's key in its state file (ADR-0073), on the server's request.
type Keys struct{ Dir string }

// Prepare creates a new key next to the current one and returns its public key.
func (k Keys) Prepare() ([]byte, error) {
	s, err := LoadState(k.Dir)
	if err != nil {
		return nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	s.PendingKey = priv.Seed()
	if err := saveState(k.Dir, s); err != nil {
		return nil, err
	}
	return pub, nil
}

// Commit switches to the prepared key, once the server stored pub.
func (k Keys) Commit(pub []byte) error {
	s, err := LoadState(k.Dir)
	if err != nil {
		return err
	}
	if len(s.PendingKey) != ed25519.SeedSize ||
		!bytes.Equal(ed25519.NewKeyFromSeed(s.PendingKey).Public().(ed25519.PublicKey), pub) {
		return errors.New("no prepared key matches")
	}
	s.PrivateKey, s.PendingKey = s.PendingKey, nil
	return saveState(k.Dir, s)
}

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
		DefaultNamespace: er.DefaultNamespace, PrivateKey: priv.Seed(),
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
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfig(fingerprint), Proxy: http.ProxyFromEnvironment},
	}
}

// Run keeps the tunnel to the server and serves handler over it until ctx ends, reconnecting
// with backoff. handler is nerdui's API in agent mode; outbox, when set, sends the agent's
// reports while the tunnel is up.
func Run(ctx context.Context, s State, version string, handler http.Handler, outbox *Outbox, logger *slog.Logger) error {
	key := ed25519.NewKeyFromSeed(s.PrivateKey)
	backoff := time.Second
	for {
		start := time.Now()
		err := serve(ctx, s, key, version, handler, outbox, logger)
		if ctx.Err() != nil {
			return nil
		}
		var refused refusedError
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

type refusedError struct{ msg string }

func (e refusedError) Error() string { return "refused by the server: " + e.msg }

func serve(ctx context.Context, s State, key ed25519.PrivateKey, version string, handler http.Handler, outbox *Outbox, logger *slog.Logger) error {
	u := s.Server + ConnectPath + "?environment=" + url.QueryEscape(s.Environment)
	u = "ws" + strings.TrimPrefix(u, "http")
	dialCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	ws, resp, err := websocket.Dial(dialCtx, u, &websocket.DialOptions{HTTPClient: httpClient(s.Fingerprint)})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return refusedError{"the environment is unknown or the agent is not enrolled"}
		}
		return err
	}
	ws.SetReadLimit(1 << 24)
	var c challenge
	if err := wsjson.Read(dialCtx, ws, &c); err != nil {
		return err
	}
	sig := ed25519.Sign(key, signedMessage(s.Environment, c.Nonce))
	if err := wsjson.Write(dialCtx, ws, proof{Version: version, Signature: sig}); err != nil {
		return err
	}
	var v verdict
	if err := wsjson.Read(dialCtx, ws, &v); err != nil {
		return err
	}
	if !v.OK {
		return refusedError{v.Error}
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

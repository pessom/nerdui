// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/pessom/nerdui/internal/notify"
	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
	"github.com/pessom/nerdui/internal/tlsutil"
)

func TestCompatible(t *testing.T) {
	for _, c := range []struct {
		server, agent string
		want          bool
	}{
		{"0.4.0", "0.4.3", true},
		{"v0.4.0", "0.4.0-alpha.1", true},
		{"0.4.0", "0.5.0", false},
		{"1.4.0", "0.4.0", false},
		{"dev", "dev", true},
		{"dev", "0.4.0", false},
	} {
		if got := Compatible(c.server, c.agent); got != c.want {
			t.Errorf("Compatible(%q, %q) = %v", c.server, c.agent, got)
		}
	}
}

func TestValidIDAndFingerprint(t *testing.T) {
	for _, id := range []string{"web-1", "a", "edge01"} {
		if err := ValidID(id); err != nil {
			t.Errorf("ValidID(%q) = %v", id, err)
		}
	}
	for _, id := range []string{"", "local", "Web", "-a", "a-", "a_b", strings.Repeat("a", 33)} {
		if ValidID(id) == nil {
			t.Errorf("ValidID(%q) accepted", id)
		}
	}
	if got := NormalizeFingerprint(" sha256:ab:CD:0f "); got != "AB:CD:0F" {
		t.Errorf("NormalizeFingerprint = %q", got)
	}
}

// TestTunnel enrols an agent, connects it and forwards HTTP and WebSocket requests through
// the tunnel, as the server does for remote environments.
func TestTunnel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now()
	if _, err := st.Write().CreateEnvironment(ctx, db.CreateEnvironmentParams{
		ID: "edge", Name: "Edge", DefaultNamespace: "default",
		EnrolTokenHash: HashToken("secret-token"), EnrolExpiresAt: now.Add(time.Hour).Unix(), Now: now.Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	reports := make(chan Report, 10)
	hub := &Hub{Store: st.Write(), Version: "0.4.0", Logger: logger,
		Reports: func(_ string, r Report) { reports <- r }}

	mux := http.NewServeMux()
	mux.HandleFunc("POST "+EnrolPath, hub.Enrol)
	mux.HandleFunc("GET "+ConnectPath, hub.Connect)
	mux.HandleFunc("/api/v1/environments/edge/", func(w http.ResponseWriter, r *http.Request) {
		hub.Forward(w, r, "edge", "7", "alice")
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	fp := tlsutil.Fingerprint(srv.Certificate())
	dataDir := t.TempDir()

	// A wrong fingerprint is refused before the token is sent.
	if _, err := Join(ctx, JoinOptions{Server: srv.URL, Token: "secret-token", Fingerprint: strings.Repeat("00:", 31) + "00", DataDir: dataDir}); err == nil ||
		!strings.Contains(err.Error(), "fingerprint") {
		t.Fatalf("join with a wrong fingerprint: %v", err)
	}
	s, err := Join(ctx, JoinOptions{Server: srv.URL + "/", Token: "secret-token", Fingerprint: "sha256:" + fp, DataDir: dataDir, Version: "0.4.1"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Environment != "edge" || s.Name != "Edge" || s.Server != srv.URL {
		t.Fatalf("state = %+v", s)
	}
	loaded, err := LoadState(dataDir)
	if err != nil || loaded.Environment != "edge" {
		t.Fatalf("LoadState = %+v, %v", loaded, err)
	}
	// The token works once.
	if _, err := Join(ctx, JoinOptions{Server: srv.URL, Token: "secret-token", Fingerprint: fp, DataDir: t.TempDir()}); err == nil {
		t.Fatal("token used twice")
	}

	// The agent's API: echoes what it received, and a WebSocket echo.
	agentMux := http.NewServeMux()
	agentMux.HandleFunc("/api/v1/environments/edge/echo", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path": r.URL.Path, "user": r.Header.Get(HeaderUser), "id": r.Header.Get(HeaderUserID),
			"cookie": r.Header.Get("Cookie"), "host": r.Host,
		})
	})
	agentMux.HandleFunc("/api/v1/environments/edge/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		typ, msg, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), typ, append([]byte("echo: "), msg...))
		}
	})
	// Reports queued while offline are sent once connected; the tunnel names the environment.
	outbox := &Outbox{Logger: logger}
	outbox.Notify(notify.Event{Kind: notify.KindContainerDied, Title: "web died", Environment: "other"})
	done := make(chan error, 1)
	go func() { done <- Run(ctx, loaded, "0.4.1", agentMux, outbox, logger) }()
	waitOnline(t, hub, "edge", true)
	if r := waitReport(t, reports); len(r.Events) != 1 || r.Events[0].Title != "web died" || r.Events[0].Environment != "edge" {
		t.Fatalf("report = %+v", r)
	}
	outbox.JobFinished("job-1", "failed", "boom")
	if r := waitReport(t, reports); len(r.Jobs) != 1 || r.Jobs[0] != (JobResult{ID: "job-1", Status: "failed", Error: "boom"}) {
		t.Fatalf("report = %+v", r)
	}
	if st := hub.Status("edge"); !st.Compatible || st.Version != "0.4.1" {
		t.Fatalf("status = %+v", st)
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/environments/edge/echo", nil)
	req.Header.Set("Cookie", "nerdui_session=x")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&got)
	_ = resp.Body.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	if got["path"] != "/api/v1/environments/edge/echo" || got["user"] != "alice" || got["id"] != "7" || got["cookie"] != "" || got["host"] != host {
		t.Fatalf("forwarded request = %v", got)
	}

	ws, _, err := websocket.Dial(ctx, "wss://"+host+"/api/v1/environments/edge/ws", &websocket.DialOptions{HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Write(ctx, websocket.MessageText, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := ws.Read(ctx); err != nil || string(msg) != "echo: hi" {
		t.Fatalf("websocket echo = %q, %v", msg, err)
	}
	_ = ws.CloseNow()

	// A dropped tunnel is reconnected by the agent.
	hub.Disconnect("edge")
	waitOnline(t, hub, "edge", true)

	// The server answers for an offline agent.
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waitOnline(t, hub, "edge", false)
	resp, err = srv.Client().Get(srv.URL + "/api/v1/environments/edge/echo")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline status = %d", resp.StatusCode)
	}
	e, _ := st.Read().GetEnvironment(context.Background(), "edge")
	if e.AgentVersion != "0.4.1" || e.LastSeenAt == 0 {
		t.Fatalf("stored environment = %+v", e)
	}
}

func waitOnline(t *testing.T, hub *Hub, env string, online bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for hub.Status(env).Online != online {
		if time.Now().After(deadline) {
			t.Fatalf("agent online = %v, want %v", !online, online)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitReport(t *testing.T, reports <-chan Report) Report {
	t.Helper()
	select {
	case r := <-reports:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("no report from the agent")
		return Report{}
	}
}

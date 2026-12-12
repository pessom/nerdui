// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
	"github.com/pessom/nerdui/internal/tlsutil"
)

func selfSigned(t *testing.T) *tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "nerdui"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// TestServerIdentityAndKeyRotation (ADR-0073): an agent learns the server's identity key over
// its pinned connection, keeps connecting when the server's certificate changes, refuses a
// server without that key, and rotates its own key, also after an unfinished rotation.
func TestServerIdentityAndKeyRotation(t *testing.T) {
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
		EnrolTokenHash: HashToken("tok"), EnrolExpiresAt: now.Add(time.Hour).Unix(), Now: now.Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, identity, _ := ed25519.GenerateKey(rand.Reader)
	hub := &Hub{Store: st.Write(), Version: "0.4.0", Logger: logger, Identity: identity}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+EnrolPath, hub.Enrol)
	mux.HandleFunc("GET "+ConnectPath, hub.Connect)
	var cert atomic.Pointer[tls.Certificate]
	cert.Store(selfSigned(t))
	// Without SNI (an IP address) only GetCertificate picks the certificate when Certificates
	// is empty, which httptest's StartTLS would fill.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		_ = httpSrv.Serve(tls.NewListener(ln, &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return cert.Load(), nil
		}}))
	}()
	defer func() { _ = httpSrv.Close() }()
	srvURL := "https://" + ln.Addr().String()
	dataDir := t.TempDir()

	s, err := Join(ctx, JoinOptions{Server: srvURL, Token: "tok", Fingerprint: tlsutil.Fingerprint(cert.Load().Leaf), DataDir: dataDir, Version: "0.4.1"})
	if err != nil || !bytes.Equal(s.ServerKey, identity.Public().(ed25519.PublicKey)) {
		t.Fatalf("join = %+v, %v", s, err)
	}
	// An agent enrolled before ADR-0073 only pins the certificate.
	s.ServerKey = nil
	if err := saveState(dataDir, s); err != nil {
		t.Fatal(err)
	}

	keys := Keys{Dir: dataDir}
	agentMux := http.NewServeMux()
	agentMux.HandleFunc("POST "+KeyPath, func(w http.ResponseWriter, _ *http.Request) {
		pub, err := keys.Prepare()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(PublicKeyMessage{PublicKey: pub})
	})
	agentMux.HandleFunc("POST "+KeyPath+"/commit", func(w http.ResponseWriter, r *http.Request) {
		var k PublicKeyMessage
		_ = json.NewDecoder(r.Body).Decode(&k)
		if err := keys.Commit(k.PublicKey); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
		}
	})
	loaded, _ := LoadState(dataDir)
	go func() { _ = Run(ctx, loaded, "0.4.1", agentMux, nil, logger) }()
	waitOnline(t, hub, "edge", true)
	if cur, _ := LoadState(dataDir); !bytes.Equal(cur.ServerKey, identity.Public().(ed25519.PublicKey)) {
		t.Fatal("the agent did not learn the server's identity key")
	}

	// A new certificate: the agent still connects, the server proves itself with its key.
	cert.Store(selfSigned(t))
	hub.Disconnect("edge")
	waitOnline(t, hub, "edge", true)

	// Rotation: the agent and the server switch to a new key; reconnecting works.
	before, _ := LoadState(dataDir)
	if err := hub.RotateKey(ctx, "edge"); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadState(dataDir)
	e, _ := st.Read().GetEnvironment(ctx, "edge")
	if bytes.Equal(before.PrivateKey, after.PrivateKey) || after.PendingKey != nil ||
		!bytes.Equal(e.PublicKey, ed25519.NewKeyFromSeed(after.PrivateKey).Public().(ed25519.PublicKey)) {
		t.Fatal("the key was not rotated on both sides")
	}
	hub.Disconnect("edge")
	waitOnline(t, hub, "edge", true)

	// An unfinished rotation: the server stored the new key, the agent did not switch.
	pub, err := keys.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write().SetEnvironmentKey(ctx, db.SetEnvironmentKeyParams{ID: "edge", PublicKey: pub, Now: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	hub.Disconnect("edge")
	waitOnline(t, hub, "edge", true)

	// A server without the identity key (another server, or a man in the middle) is refused.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	hub.Identity = other
	hub.Disconnect("edge")
	time.Sleep(2 * time.Second)
	if hub.Status("edge").Online {
		t.Fatal("the agent connected to a server that did not prove the enrolled identity")
	}
}

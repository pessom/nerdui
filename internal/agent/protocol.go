// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package agent connects remote hosts to a nerdui server (#69, #70, ADR-0062). An agent is
// nerdui in agent mode: it keeps an outbound WebSocket to the server, multiplexed with yamux,
// and serves the environment API of its host over it. The server forwards requests for the
// agent's environment through that tunnel after authorizing them.
package agent

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

// Paths of the server endpoints agents call, relative to the server URL (with its base path).
const (
	EnrolPath   = "/api/v1/agents/enrol"
	ConnectPath = "/api/v1/agents/connect"
)

// Headers the server sets on forwarded requests: who made the request. The agent trusts
// them because only the server can reach it.
const (
	HeaderUser   = "X-Nerdui-Agent-User"
	HeaderUserID = "X-Nerdui-Agent-User-Id"
	// HeaderHostExec is "1" when the user may run commands on the host (host:exec): the agent
	// checks it for scripts on the host (ADR-0071), since it checks no permissions itself.
	HeaderHostExec = "X-Nerdui-Agent-Host-Exec"
	// HeaderPrivileged is "1" when the user may deploy options that give power over the host
	// (containers:privileged, ADR-0078).
	HeaderPrivileged = "X-Nerdui-Agent-Privileged"
)

// EnrolTTL is how long an enrolment token is valid.
const EnrolTTL = time.Hour

// EnrolRequest is sent by `nerdui agent join`.
type EnrolRequest struct {
	Token     string `json:"token"`
	PublicKey []byte `json:"publicKey"`
	Version   string `json:"version"`
}

// EnrolResponse tells the agent which environment it serves.
type EnrolResponse struct {
	Environment      string `json:"environment"`
	Name             string `json:"name"`
	DefaultNamespace string `json:"defaultNamespace"`
	// ServerKey is the server's identity key (ADR-0073), set when the server serves TLS itself.
	ServerKey []byte `json:"serverKey,omitempty"`
}

// challenge is the server's first message on a new tunnel. With TLS served by the server, it
// proves the server's identity: ServerProof signs the nonce and the TLS session's keying
// material with ServerKey (ADR-0073), so it is valid only on this connection.
type challenge struct {
	Nonce       []byte `json:"nonce"`
	ServerKey   []byte `json:"serverKey,omitempty"`
	ServerProof []byte `json:"serverProof,omitempty"`
}

// proof is the agent's answer: its version and the signed nonce. Bound signatures include
// the TLS session's keying material, so they are not valid relayed to another connection.
type proof struct {
	Version   string `json:"version"`
	Signature []byte `json:"signature"`
	Bound     bool   `json:"bound,omitempty"`
}

// ekmLabel and ekmLength export keying material of the TLS session (RFC 5705) that both ends
// sign: a man in the middle has two different sessions.
const (
	ekmLabel  = "EXPORTER-nerdui-agent-tunnel"
	ekmLength = 32
)

// exportKeyingMaterial returns the keying material of a TLS session, or nil without TLS.
func exportKeyingMaterial(cs *tls.ConnectionState) []byte {
	if cs == nil {
		return nil
	}
	ekm, err := cs.ExportKeyingMaterial(ekmLabel, nil, ekmLength)
	if err != nil {
		return nil
	}
	return ekm
}

// serverMessage is what the server signs with its identity key.
func serverMessage(env string, nonce, ekm []byte) []byte {
	return []byte("nerdui-server-identity\n" + env + "\n" + hex.EncodeToString(nonce) + "\n" + hex.EncodeToString(ekm))
}

// boundMessage is what an agent signs on a TLS connection.
func boundMessage(env string, nonce, ekm []byte) []byte {
	return []byte("nerdui-agent-connect-bound\n" + env + "\n" + hex.EncodeToString(nonce) + "\n" + hex.EncodeToString(ekm))
}

// verdict ends the handshake; Error is set when the server refuses the agent.
type verdict struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// signedMessage is what the agent signs: bound to the environment and the nonce, so a
// signature is useless for another environment or connection.
func signedMessage(env string, nonce []byte) []byte {
	return []byte("nerdui-agent-connect\n" + env + "\n" + hex.EncodeToString(nonce))
}

// verifyProof checks the agent's signature with its enrolled key. ekm is the server's keying
// material of the session; a bound signature needs it.
func verifyProof(key []byte, env string, nonce, ekm []byte, p proof) bool {
	if len(key) != ed25519.PublicKeySize {
		return false
	}
	if p.Bound {
		return ekm != nil && ed25519.Verify(key, boundMessage(env, nonce, ekm), p.Signature)
	}
	return ed25519.Verify(key, signedMessage(env, nonce), p.Signature)
}

// verifyServer checks the server's proof of its identity on this session.
func verifyServer(key []byte, env string, ekm []byte, c challenge) bool {
	return len(key) == ed25519.PublicKeySize && ekm != nil && ed25519.Verify(key, serverMessage(env, c.Nonce, ekm), c.ServerProof)
}

// HashToken returns the stored form of an enrolment token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

var versionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.`)

// Compatible reports whether agent and server versions can work together: the same
// major.minor (ADR-0062). Development builds ("dev") are compatible with each other only.
func Compatible(server, agent string) bool {
	s, a := versionRe.FindStringSubmatch(server), versionRe.FindStringSubmatch(agent)
	if s == nil || a == nil {
		return server == agent
	}
	return s[1] == a[1] && s[2] == a[2]
}

var envIDRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// ValidID checks an environment ID: lowercase letters, digits and dashes, as in URLs.
func ValidID(id string) error {
	if id == "local" || !envIDRe.MatchString(id) {
		return fmt.Errorf("environment ID %q: use 1–32 lowercase letters, digits and dashes, not \"local\"", id)
	}
	return nil
}

// NormalizeFingerprint turns "sha256:ab:cd…" or "ABCD…" into the colon-separated upper-case
// form tlsutil.Fingerprint returns.
func NormalizeFingerprint(fp string) string {
	fp = strings.TrimPrefix(strings.TrimSpace(fp), "sha256:")
	fp = strings.ToUpper(strings.ReplaceAll(fp, ":", ""))
	parts := make([]string, 0, len(fp)/2)
	for i := 0; i+1 < len(fp); i += 2 {
		parts = append(parts, fp[i:i+2])
	}
	return strings.Join(parts, ":")
}

// muxConfig is the yamux configuration of both ends.
func muxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.EnableKeepAlive = true
	c.KeepAliveInterval = 20 * time.Second
	c.ConnectionWriteTimeout = 30 * time.Second
	c.LogOutput = nil
	c.Logger = discardLogger{}
	return c
}

type discardLogger struct{}

func (discardLogger) Print(...any)          {}
func (discardLogger) Printf(string, ...any) {}
func (discardLogger) Println(...any)        {}

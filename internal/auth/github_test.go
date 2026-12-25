// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/pessom/nerdui/internal/secretbox"
)

// fakeGitHub is GitHub Enterprise Server enough for a sign-in: OAuth and the user API.
type fakeGitHub struct {
	srv *httptest.Server

	mu    sync.Mutex
	user  githubUser
	codes map[string]string // code -> challenge
	scope string            // of the last authorization
}

type githubUser struct {
	id    int64
	login string
	orgs  []string
	teams []string // org/slug
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{codes: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != "gh-client" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") != "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		g.mu.Lock()
		code := randomToken(8)
		g.codes[code] = q.Get("code_challenge")
		g.scope = q.Get("scope")
		g.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		id, secret, ok := r.BasicAuth()
		if !ok {
			id, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		g.mu.Lock()
		challenge, found := g.codes[r.Form.Get("code")]
		delete(g.codes, r.Form.Get("code"))
		g.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		w.Header().Set("Content-Type", "application/json")
		if !found || id != "gh-client" || secret != "gh-secret" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gho_token", "token_type": "bearer"})
	})
	api := func(path string, fn func(u githubUser) any) {
		mux.HandleFunc("/api/v3"+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer gho_token" {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
				return
			}
			g.mu.Lock()
			u := g.user
			g.mu.Unlock()
			_ = json.NewEncoder(w).Encode(fn(u))
		})
	}
	api("/user", func(u githubUser) any { return map[string]any{"id": u.id, "login": u.login} })
	api("/user/orgs", func(u githubUser) any {
		out := []map[string]string{}
		for _, o := range u.orgs {
			out = append(out, map[string]string{"login": o})
		}
		return out
	})
	api("/user/teams", func(u githubUser) any {
		out := []map[string]any{}
		for _, t := range u.teams {
			org, slug, _ := strings.Cut(t, "/")
			out = append(out, map[string]any{"slug": slug, "organization": map[string]string{"login": org}})
		}
		return out
	})
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) signIn(u githubUser) {
	g.mu.Lock()
	g.user = u
	g.mu.Unlock()
}

// TestGitHubSignIn: members of the organization or team sign in and get an account; the
// link is the GitHub user ID, not the login, which users can change (#99, ADR-0083).
func TestGitHubSignIn(t *testing.T) {
	e := newEnv(t, false)
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	e.svc.opts.Box = box
	gh := newFakeGitHub(t)
	c := newServer(t, e)
	ctx := context.Background()
	secret := "gh-secret"

	// GitHub without an organization or team is refused: logins can be taken over.
	if _, err := e.svc.SetOIDCSettings(ctx, OIDCSettings{Enabled: true, Provider: ProviderGitHub, Issuer: gh.srv.URL, ClientID: "gh-client", ClientSecret: &secret}); err == nil {
		t.Fatal("GitHub without a group accepted")
	}
	saved, err := e.svc.SetOIDCSettings(ctx, OIDCSettings{
		Enabled: true, Provider: ProviderGitHub, Issuer: gh.srv.URL, ClientID: "gh-client", ClientSecret: &secret, Group: "Acme",
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Provider != ProviderGitHub || saved.Group != "acme" {
		t.Errorf("saved %+v", saved)
	}

	// A member of the organization gets an account named after the login.
	gh.signIn(githubUser{id: 42, login: "octo-cat", orgs: []string{"ACME", "other"}})
	if target := ssoLogin(t, c); target != "/stacks" {
		t.Fatalf("octo-cat: %s", target)
	}
	if gh.scope != "read:user read:org" {
		t.Errorf("scope %q", gh.scope)
	}
	u, err := e.st.Read().GetUserByUsername(ctx, "octo-cat")
	if err != nil || u.OidcIdentity.String != gh.srv.URL+" 42" || u.Role != "viewer" {
		t.Fatalf("user %+v %v", u, err)
	}

	fails := func(gu githubUser, want string) {
		t.Helper()
		b := newServer(t, e)
		b.base = c.base
		gh.signIn(gu)
		if target := ssoLogin(t, b); !strings.Contains(target, "sso_error") || !strings.Contains(target, want) {
			t.Errorf("%+v: %s", gu, target)
		}
	}
	// Not a member.
	fails(githubUser{id: 7, login: "mallory", orgs: []string{"other"}}, "not+allowed")
	// Renamed: the same GitHub user signs in to the same account.
	b := newServer(t, e)
	b.base = c.base
	gh.signIn(githubUser{id: 42, login: "octo-renamed", orgs: []string{"acme"}})
	if target := ssoLogin(t, b); target != "/stacks" {
		t.Errorf("renamed: %s", target)
	}
	// Someone who took the old login is another GitHub user: not linked to octo-cat.
	fails(githubUser{id: 99, login: "octo-cat", orgs: []string{"acme"}}, "linked+to+another")

	// A team.
	if _, err := e.svc.SetOIDCSettings(ctx, OIDCSettings{
		Enabled: true, Provider: ProviderGitHub, Issuer: gh.srv.URL, ClientID: "gh-client", Group: "acme/ops",
	}); err != nil {
		t.Fatal(err)
	}
	fails(githubUser{id: 43, login: "dev", orgs: []string{"acme"}, teams: []string{"acme/devs"}}, "not+allowed")
	d := newServer(t, e)
	d.base = c.base
	gh.signIn(githubUser{id: 44, login: "op", orgs: []string{"acme"}, teams: []string{"acme/ops"}})
	if target := ssoLogin(t, d); target != "/stacks" {
		t.Errorf("team member: %s", target)
	}
}

func TestGitHubEndpoints(t *testing.T) {
	for base, want := range map[string]string{
		"":                           "https://github.com/login/oauth/authorize https://api.github.com",
		"https://github.com/":        "https://github.com/login/oauth/authorize https://api.github.com",
		"https://ghe.example.com":    "https://ghe.example.com/login/oauth/authorize https://ghe.example.com/api/v3",
		"https://ghe.example.com///": "https://ghe.example.com/login/oauth/authorize https://ghe.example.com/api/v3",
	} {
		e, api := githubEndpoints(base)
		if got := fmt.Sprintf("%s %s", e.AuthURL, api); got != want {
			t.Errorf("%q: %s", base, got)
		}
	}
}

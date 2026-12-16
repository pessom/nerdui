// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package secretstores

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/secretbox"
	"github.com/pessom/nerdui/internal/store"
)

func newService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	box, err := secretbox.LoadOrCreate(filepath.Join(t.TempDir(), secretbox.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return &Service{Store: st.Write(), Box: box}
}

func TestParseRef(t *testing.T) {
	r, err := ParseRef("secret://vault/app/db#password")
	if err != nil || r != (Ref{Store: "vault", Path: "app/db", Key: "password"}) {
		t.Fatalf("ParseRef = %+v, %v", r, err)
	}
	if r, err := ParseRef("secret://bw/0b6c5c4e-1c3a-4d2b-9f1e-1a2b3c4d5e6f"); err != nil || r.Key != "" {
		t.Fatalf("no key: %+v, %v", r, err)
	}
	for _, bad := range []string{"vault/app#x", "secret://", "secret://Vault/x#y", "secret://vault/#x", "secret://vault/../x#y"} {
		if _, err := ParseRef(bad); !errdefs.IsInvalidArgument(err) {
			t.Errorf("ParseRef(%q) = %v", bad, err)
		}
	}
}

// fakeVault answers KV v2 and v1 reads, AppRole sign-in and token lookups.
func fakeVault() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/auth/approle/login" {
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["role_id"] != "role" || in["secret_id"] != "sid" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"errors":["invalid role or secret ID"]}`))
				return
			}
			_, _ = w.Write([]byte(`{"auth":{"client_token":"approle-token"}}`))
			return
		}
		if tok := r.Header.Get("X-Vault-Token"); tok != "root" && tok != "approle-token" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":["permission denied"]}`))
			return
		}
		if r.Header.Get("X-Vault-Namespace") != "team" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.URL.Path {
		case "/v1/auth/token/lookup-self":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case "/v1/kv/data/app/db":
			_, _ = w.Write([]byte(`{"data":{"data":{"password":"s3cret","port":5432}}}`))
		case "/v1/old/app":
			_, _ = w.Write([]byte(`{"data":{"token":"v1-value"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[]}`))
		}
	}))
}

func TestVault(t *testing.T) {
	srv := fakeVault()
	defer srv.Close()
	ctx := context.Background()
	s := newService(t)
	tok, err := s.Create(ctx, Input{Name: "vault", Kind: KindVault, Settings: Settings{Address: srv.URL + "/", Mount: "/kv/", Namespace: "team"},
		Credentials: &Credentials{Token: "root"}}, "admin")
	if err != nil || tok.Settings.Address != srv.URL || tok.Settings.Mount != "kv" || tok.Settings.KVVersion != 2 || !tok.HasCredentials {
		t.Fatalf("create = %+v, %v", tok, err)
	}
	if _, err := s.Create(ctx, Input{Name: "vault", Kind: KindVault, Settings: Settings{Address: srv.URL}, Credentials: &Credentials{Token: "x"}}, ""); !errdefs.IsConflict(err) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.Create(ctx, Input{Name: "nocreds", Kind: KindVault, Settings: Settings{Address: srv.URL}}, ""); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("no token: %v", err)
	}
	role, err := s.Create(ctx, Input{Name: "role", Kind: KindVault, Settings: Settings{Address: srv.URL, Mount: "old", KVVersion: 1, Namespace: "team", Auth: "approle", RoleID: "role"},
		Credentials: &Credentials{SecretID: "sid"}, Environments: []string{"prod"}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, tok.ID, ""); err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := s.Check(ctx, tok.ID, "secret://vault/app/missing#x"); !errdefs.IsNotFound(err) {
		t.Fatalf("check missing: %v", err)
	}

	vars := map[string]string{
		"PLAIN": "x", "DB_PASSWORD": "secret://vault/app/db#password", "DB_PORT": "secret://vault/app/db#port",
		"TOKEN": "secret://role/app#token",
	}
	got, err := s.Resolve(ctx, "prod", vars)
	if err != nil {
		t.Fatal(err)
	}
	if got["PLAIN"] != "x" || got["DB_PASSWORD"] != "s3cret" || got["DB_PORT"] != "5432" || got["TOKEN"] != "v1-value" {
		t.Fatalf("Resolve = %v", got)
	}
	if vars["DB_PASSWORD"] != "secret://vault/app/db#password" {
		t.Fatal("Resolve changed its input")
	}
	// The AppRole store is for prod only.
	if _, err := s.Resolve(ctx, "dev", vars); !errdefs.IsPermissionDenied(err) {
		t.Fatalf("dev: %v", err)
	}
	for ref, check := range map[string]func(error) bool{
		"secret://vault/app/db#nope": errdefs.IsNotFound,
		"secret://vault/app/db":      errdefs.IsInvalidArgument,
		"secret://other/app#x":       errdefs.IsNotFound,
	} {
		if _, err := s.Resolve(ctx, "prod", map[string]string{"V": ref}); !check(err) {
			t.Errorf("%s: %v", ref, err)
		}
	}

	// A wrong token, then a new one; keeping the credentials on update.
	if _, err := s.Update(ctx, tok.ID, Input{Name: "vault2", Settings: tok.Settings, Credentials: &Credentials{Token: "wrong"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, tok.ID, ""); !errdefs.IsPermissionDenied(err) {
		t.Fatalf("wrong token: %v", err)
	}
	if _, err := s.Update(ctx, tok.ID, Input{Name: "vault2", Settings: tok.Settings, Credentials: &Credentials{Token: "root"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, tok.ID, Input{Name: "vault", Settings: tok.Settings}); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, tok.ID, "secret://vault/app/db#password"); err != nil {
		t.Fatalf("renamed back, credentials kept: %v", err)
	}
	if err := s.Delete(ctx, role.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx); len(list) != 1 || list[0].Name != "vault" {
		t.Fatalf("List = %+v", list)
	}
}

// The test vector of Bitwarden's SDK (crates/bitwarden-core/src/auth/access_token.rs).
const testAccessToken = "0.ec2c1d46-6a4b-4751-a310-af9601317f2d.C2IgxjjLF7qSshsbwe8JGcbM075YXw:X8vbvA0bduihIDe/qrzIQQ=="

func TestAccessTokenStretch(t *testing.T) {
	tok, err := parseAccessToken(testAccessToken)
	if err != nil {
		t.Fatal(err)
	}
	k, err := tok.stretch()
	if err != nil {
		t.Fatal(err)
	}
	got := base64.StdEncoding.EncodeToString(append(append([]byte{}, k.enc...), k.mac...))
	if want := "H9/oIRLtL9nGCQOVDjSMoEbJsjWXSOCb3qeyDt6ckzS3FhyboEDWyTP/CQfbIszNmAVg2ExFganG1FVFGXO/Jg=="; got != want {
		t.Fatalf("stretched key = %s", got)
	}
	if _, err := parseAccessToken(strings.TrimSuffix(testAccessToken, "==")); err != nil {
		t.Fatalf("unpadded key: %v", err)
	}
	for _, bad := range []string{"", "1.ec2c1d46-6a4b-4751-a310-af9601317f2d.x:X8vbvA0bduihIDe/qrzIQQ==", "0.nope.x:X8vbvA0bduihIDe/qrzIQQ==", "0.ec2c1d46-6a4b-4751-a310-af9601317f2d.x:AAAA"} {
		if _, err := parseAccessToken(bad); !errdefs.IsInvalidArgument(err) {
			t.Errorf("parse(%q) = %v", bad, err)
		}
	}
}

// encrypt makes an EncString of type 2, as Bitwarden does.
func encrypt(t *testing.T, k symmetricKey, plain []byte) string {
	t.Helper()
	iv := make([]byte, aes.BlockSize)
	_, _ = rand.Read(iv)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	data := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, _ := aes.NewCipher(k.enc)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
	m := hmac.New(sha256.New, k.mac)
	m.Write(iv)
	m.Write(data)
	b64 := base64.StdEncoding.EncodeToString
	return "2." + b64(iv) + "|" + b64(data) + "|" + b64(m.Sum(nil))
}

func TestBitwarden(t *testing.T) {
	tok, _ := parseAccessToken(testAccessToken)
	tokenKey, _ := tok.stretch()
	orgRaw := make([]byte, 64)
	_, _ = rand.Read(orgRaw)
	org := symmetricKey{enc: orgRaw[:32], mac: orgRaw[32:]}
	payload, _ := json.Marshal(map[string]string{"encryptionKey": base64.StdEncoding.EncodeToString(orgRaw)})
	const id = "0b6c5c4e-1c3a-4d2b-9f1e-1a2b3c4d5e6f"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/identity/connect/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != "api.secrets" ||
				r.Form.Get("client_id") != tok.clientID || r.Form.Get("client_secret") != tok.clientSecret {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "bearer-1", "expires_in": 3600, "encrypted_payload": encrypt(t, tokenKey, payload)})
		case r.URL.Path == "/api/secrets/"+id && r.Header.Get("Authorization") == "Bearer bearer-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "key": encrypt(t, org, []byte("DB_PASSWORD")),
				"value": encrypt(t, org, []byte("hunter2")), "note": encrypt(t, org, []byte("rotated monthly"))})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	s := newService(t)
	s.Client = srv.Client()
	if _, err := s.Create(ctx, Input{Name: "bw", Kind: KindBitwarden, Settings: Settings{IdentityURL: "http://x"}, Credentials: &Credentials{AccessToken: testAccessToken}}, ""); !errdefs.IsInvalidArgument(err) {
		t.Fatalf("plain http URL: %v", err)
	}
	st, err := s.Create(ctx, Input{Name: "bw", Kind: KindBitwarden, Credentials: &Credentials{AccessToken: testAccessToken},
		Settings: Settings{IdentityURL: "https://identity.example", APIURL: "https://api.example"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	// The test server speaks plain HTTP: point the store at it directly.
	r, _ := s.Store.GetSecretStore(ctx, st.ID)
	b, _, err := s.backend(r)
	if err != nil {
		t.Fatal(err)
	}
	bw := b.(*bitwarden)
	bw.settings.IdentityURL, bw.settings.APIURL = srv.URL+"/identity", srv.URL+"/api"
	for key, want := range map[string]string{"": "hunter2", "value": "hunter2", "note": "rotated monthly", "key": "DB_PASSWORD"} {
		got, err := bw.get(ctx, id, key)
		if err != nil || got != want {
			t.Errorf("get #%s = %q, %v", key, got, err)
		}
	}
	if _, err := bw.get(ctx, "1b6c5c4e-1c3a-4d2b-9f1e-1a2b3c4d5e6f", ""); !errdefs.IsNotFound(err) {
		t.Errorf("missing secret: %v", err)
	}
	if _, err := bw.get(ctx, "app/db", ""); !errdefs.IsInvalidArgument(err) {
		t.Errorf("not an ID: %v", err)
	}
	// A wrong key does not open the payload.
	wrong := &bitwarden{settings: bw.settings, client: bw.client, creds: Credentials{AccessToken: strings.Replace(testAccessToken, "X8vb", "Y8vb", 1)}}
	if err := wrong.check(ctx); err == nil {
		t.Error("a wrong token signed in")
	}
}

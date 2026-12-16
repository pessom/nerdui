// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package secretstores reads secret values from external stores (#36, ADR-0079): HashiCorp
// Vault or OpenBao, and Bitwarden Secrets Manager. A stack variable whose value is a reference,
// secret://<store>/<path>#<key>, gets the secret's value when the stack is deployed. The
// server keeps the stores and their credentials and resolves references for its own hosts and
// for agents, which never see the credentials.
package secretstores

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/secretbox"
	"github.com/pessom/nerdui/internal/store/db"
)

// Kinds of stores.
const (
	KindVault     = "vault"
	KindBitwarden = "bitwarden"
)

// RefPrefix starts a reference to a secret in a store.
const RefPrefix = "secret://"

// Settings are the non-secret settings of a store.
type Settings struct {
	// Address is Vault's URL, e.g. https://vault.example.com:8200.
	Address string `json:"address,omitempty"`
	// Mount is the KV secrets engine's path; empty: secret.
	Mount string `json:"mount,omitempty"`
	// KVVersion is 1 or 2 (default).
	KVVersion int `json:"kvVersion,omitempty"`
	// Namespace is a Vault Enterprise or OpenBao namespace.
	Namespace string `json:"namespace,omitempty"`
	// Auth is token (default) or approle.
	Auth string `json:"auth,omitempty"`
	// RoleID and AppRoleMount (default approle) are for AppRole sign-in.
	RoleID       string `json:"roleId,omitempty"`
	AppRoleMount string `json:"approleMount,omitempty"`
	// IdentityURL and APIURL are Bitwarden's; empty: bitwarden.com (US cloud).
	IdentityURL string `json:"identityUrl,omitempty"`
	APIURL      string `json:"apiUrl,omitempty"`
	// CACert is a PEM certificate authority for the store's TLS certificate.
	CACert string `json:"caCert,omitempty"`
}

// Credentials are the secret settings of a store; they are never returned by the API.
type Credentials struct {
	// Token is a Vault token (auth token).
	Token string `json:"token,omitempty"`
	// SecretID is the AppRole secret ID.
	SecretID string `json:"secretId,omitempty"`
	// AccessToken is a Bitwarden machine account's access token.
	AccessToken string `json:"accessToken,omitempty"`
}

// Store is a configured store.
type Store struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Settings Settings `json:"settings"`
	// Environments may use the store; empty: every environment.
	Environments []string `json:"environments"`
	// HasCredentials is set when credentials are stored.
	HasCredentials bool      `json:"hasCredentials"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// Input creates or changes a store.
type Input struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Settings     Settings `json:"settings"`
	Environments []string `json:"environments"`
	// Credentials replace the stored ones; nil keeps them.
	Credentials *Credentials `json:"credentials,omitempty"`
}

// DB is the store of the stores.
type DB interface {
	ListSecretStores(ctx context.Context) ([]db.SecretStore, error)
	GetSecretStore(ctx context.Context, id int64) (db.SecretStore, error)
	GetSecretStoreByName(ctx context.Context, name string) (db.SecretStore, error)
	CreateSecretStore(ctx context.Context, arg db.CreateSecretStoreParams) (db.SecretStore, error)
	UpdateSecretStore(ctx context.Context, arg db.UpdateSecretStoreParams) (db.SecretStore, error)
	DeleteSecretStore(ctx context.Context, id int64) (int64, error)
}

// Service manages the stores and resolves references.
type Service struct {
	Store DB
	Box   *secretbox.Box
	// Client makes the requests; nil uses a client with a 15 s timeout.
	Client *http.Client
	now    func() time.Time
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errdefs.ErrInvalidArgument, fmt.Sprintf(format, args...))
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func aad(name string) string { return "secret-store/" + name }

func (s *Service) toStore(r db.SecretStore) (Store, error) {
	st := Store{
		ID: r.ID, Name: r.Name, Kind: r.Kind, HasCredentials: r.Credentials != "", CreatedBy: r.CreatedBy,
		CreatedAt: time.Unix(r.CreatedAt, 0).UTC(), UpdatedAt: time.Unix(r.UpdatedAt, 0).UTC(),
	}
	if err := json.Unmarshal([]byte(r.Settings), &st.Settings); err != nil {
		return st, fmt.Errorf("secret store %s: settings: %w", r.Name, err)
	}
	if err := json.Unmarshal([]byte(r.Environments), &st.Environments); err != nil {
		return st, fmt.Errorf("secret store %s: environments: %w", r.Name, err)
	}
	if st.Environments == nil {
		st.Environments = []string{}
	}
	return st, nil
}

// List returns the stores.
func (s *Service) List(ctx context.Context) ([]Store, error) {
	rows, err := s.Store.ListSecretStores(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Store, 0, len(rows))
	for _, r := range rows {
		st, err := s.toStore(r)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: no such secret store", errdefs.ErrNotFound)
	}
	return err
}

// Get returns a store.
func (s *Service) Get(ctx context.Context, id int64) (Store, error) {
	r, err := s.Store.GetSecretStore(ctx, id)
	if err != nil {
		return Store{}, notFound(err)
	}
	return s.toStore(r)
}

func normalize(in *Input) error {
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) {
		return invalid("name: lowercase letters, digits, - and _, up to 63 characters")
	}
	st := &in.Settings
	switch in.Kind {
	case KindVault:
		u, err := url.Parse(strings.TrimSpace(st.Address))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return invalid("address: an http(s) URL such as https://vault.example.com:8200")
		}
		st.Address = strings.TrimSuffix(u.String(), "/")
		st.Mount = strings.Trim(st.Mount, "/ ")
		if st.KVVersion == 0 {
			st.KVVersion = 2
		}
		if st.KVVersion != 1 && st.KVVersion != 2 {
			return invalid("kvVersion: 1 or 2")
		}
		switch st.Auth {
		case "", "token":
			st.Auth = "token"
		case "approle":
			if strings.TrimSpace(st.RoleID) == "" {
				return invalid("roleId is required for AppRole")
			}
			st.AppRoleMount = strings.Trim(st.AppRoleMount, "/ ")
		default:
			return invalid("auth: token or approle")
		}
		st.IdentityURL, st.APIURL = "", ""
	case KindBitwarden:
		for _, p := range []*string{&st.IdentityURL, &st.APIURL} {
			*p = strings.TrimSuffix(strings.TrimSpace(*p), "/")
			if *p == "" {
				continue
			}
			if u, err := url.Parse(*p); err != nil || u.Scheme != "https" || u.Host == "" {
				return invalid("Bitwarden URLs must be https URLs")
			}
		}
		*st = Settings{IdentityURL: st.IdentityURL, APIURL: st.APIURL, CACert: st.CACert}
	default:
		return invalid("kind: vault or bitwarden")
	}
	if st.CACert = strings.TrimSpace(st.CACert); st.CACert != "" {
		if !x509.NewCertPool().AppendCertsFromPEM([]byte(st.CACert)) {
			return invalid("caCert: no PEM certificate")
		}
	}
	if in.Environments == nil {
		in.Environments = []string{}
	}
	sort.Strings(in.Environments)
	in.Environments = slices.Compact(in.Environments)
	return nil
}

func (s *Service) seal(name string, c Credentials) (string, error) {
	if c == (Credentials{}) {
		return "", nil
	}
	b, err := json.Marshal(c) //nolint:gosec // G117: sealed below, never returned
	if err != nil {
		return "", err
	}
	return s.Box.Seal(string(b), aad(name))
}

func checkCredentials(kind string, st Settings, c Credentials) error {
	switch {
	case kind == KindVault && st.Auth == "token" && c.Token == "":
		return invalid("a Vault token is required")
	case kind == KindVault && st.Auth == "approle" && c.SecretID == "":
		return invalid("the AppRole secret ID is required")
	case kind == KindBitwarden:
		if _, err := parseAccessToken(c.AccessToken); err != nil {
			return err
		}
	}
	return nil
}

// Create adds a store.
func (s *Service) Create(ctx context.Context, in Input, user string) (Store, error) {
	if err := normalize(&in); err != nil {
		return Store{}, err
	}
	var c Credentials
	if in.Credentials != nil {
		c = *in.Credentials
	}
	if err := checkCredentials(in.Kind, in.Settings, c); err != nil {
		return Store{}, err
	}
	sealed, err := s.seal(in.Name, c)
	if err != nil {
		return Store{}, err
	}
	settings, _ := json.Marshal(in.Settings)
	envs, _ := json.Marshal(in.Environments)
	r, err := s.Store.CreateSecretStore(ctx, db.CreateSecretStoreParams{
		Name: in.Name, Kind: in.Kind, Settings: string(settings), Credentials: sealed,
		Environments: string(envs), CreatedBy: user, Now: s.clock().Unix(),
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Store{}, fmt.Errorf("%w: a secret store named %s exists", errdefs.ErrConflict, in.Name)
		}
		return Store{}, err
	}
	return s.toStore(r)
}

// Update changes a store; its kind stays.
func (s *Service) Update(ctx context.Context, id int64, in Input) (Store, error) {
	cur, err := s.Store.GetSecretStore(ctx, id)
	if err != nil {
		return Store{}, notFound(err)
	}
	in.Kind = cur.Kind
	if err := normalize(&in); err != nil {
		return Store{}, err
	}
	var c Credentials
	if in.Credentials != nil {
		c = *in.Credentials
	} else if c, err = s.credentials(cur); err != nil {
		return Store{}, err
	}
	if err := checkCredentials(in.Kind, in.Settings, c); err != nil {
		return Store{}, err
	}
	// The credentials are sealed with the name: sealed again on a rename.
	sealed, err := s.seal(in.Name, c)
	if err != nil {
		return Store{}, err
	}
	settings, _ := json.Marshal(in.Settings)
	envs, _ := json.Marshal(in.Environments)
	r, err := s.Store.UpdateSecretStore(ctx, db.UpdateSecretStoreParams{
		ID: id, Name: in.Name, Settings: string(settings), Credentials: sealed,
		Environments: string(envs), Now: s.clock().Unix(),
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Store{}, fmt.Errorf("%w: a secret store named %s exists", errdefs.ErrConflict, in.Name)
		}
		return Store{}, notFound(err)
	}
	return s.toStore(r)
}

// Delete removes a store; references to it then fail.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.Store.DeleteSecretStore(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: no such secret store", errdefs.ErrNotFound)
	}
	return nil
}

func (s *Service) credentials(r db.SecretStore) (Credentials, error) {
	var c Credentials
	if r.Credentials == "" {
		return c, nil
	}
	plain, err := s.Box.Open(r.Credentials, aad(r.Name))
	if err != nil {
		return c, fmt.Errorf("secret store %s: credentials: %w", r.Name, err)
	}
	return c, json.Unmarshal([]byte(plain), &c)
}

func (s *Service) httpClient(st Settings) (*http.Client, error) {
	if st.CACert == "" {
		if s.Client != nil {
			return s.Client, nil
		}
		return &http.Client{Timeout: 15 * time.Second}, nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(st.CACert)) {
		return nil, errors.New("caCert: no PEM certificate")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}, nil
}

// backend reads secrets from one store.
type backend interface {
	// get returns the value of key in the secret at path.
	get(ctx context.Context, path, key string) (string, error)
	// check signs in and reports whether the store answers.
	check(ctx context.Context) error
}

func (s *Service) backend(r db.SecretStore) (backend, Store, error) {
	st, err := s.toStore(r)
	if err != nil {
		return nil, st, err
	}
	c, err := s.credentials(r)
	if err != nil {
		return nil, st, err
	}
	client, err := s.httpClient(st.Settings)
	if err != nil {
		return nil, st, err
	}
	switch r.Kind {
	case KindVault:
		return &vault{settings: st.Settings, creds: c, client: client}, st, nil
	case KindBitwarden:
		return &bitwarden{settings: st.Settings, creds: c, client: client}, st, nil
	}
	return nil, st, fmt.Errorf("secret store %s: unknown kind %q", r.Name, r.Kind)
}

// Check signs in to a store and, with ref, reads that secret (its value is not returned).
func (s *Service) Check(ctx context.Context, id int64, ref string) error {
	r, err := s.Store.GetSecretStore(ctx, id)
	if err != nil {
		return notFound(err)
	}
	b, _, err := s.backend(r)
	if err != nil {
		return err
	}
	if ref == "" {
		return b.check(ctx)
	}
	p, err := ParseRef(ref)
	if err != nil {
		return err
	}
	if p.Store != r.Name {
		return invalid("the reference names the store %q", p.Store)
	}
	_, err = b.get(ctx, p.Path, p.Key)
	return err
}

// Ref is a parsed reference.
type Ref struct {
	Store, Path, Key string
}

// IsRef reports whether a variable value is a reference to a secret store.
func IsRef(v string) bool { return strings.HasPrefix(v, RefPrefix) }

// ParseRef parses secret://<store>/<path>[#<key>].
func ParseRef(v string) (Ref, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(v), RefPrefix)
	if !ok {
		return Ref{}, invalid("a secret reference starts with %s", RefPrefix)
	}
	rest, key, _ := strings.Cut(rest, "#")
	store, path, _ := strings.Cut(rest, "/")
	path = strings.Trim(path, "/")
	if !nameRe.MatchString(store) || path == "" || strings.Contains(path, "..") {
		return Ref{}, invalid("a secret reference is %s<store>/<path>#<key>", RefPrefix)
	}
	return Ref{Store: store, Path: path, Key: key}, nil
}

// Resolve replaces the references among vars with the secrets' values, for a stack of the
// environment env. A store that env may not use, or a secret that cannot be read, is an error
// naming the variable.
func (s *Service) Resolve(ctx context.Context, env string, vars map[string]string) (map[string]string, error) {
	var refs []string
	for _, v := range vars {
		if IsRef(v) {
			refs = append(refs, v)
		}
	}
	if len(refs) == 0 {
		return vars, nil
	}
	values, err := s.ResolveRefs(ctx, env, refs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(vars))
	for _, k := range slices.Sorted(mapsKeys(vars)) {
		v := vars[k]
		if IsRef(v) {
			v = values[v]
		}
		out[k] = v
	}
	return out, nil
}

func mapsKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// ResolveRefs returns the values of references for the environment env.
func (s *Service) ResolveRefs(ctx context.Context, env string, refs []string) (map[string]string, error) {
	backends := map[string]backend{}
	out := map[string]string{}
	for _, raw := range refs {
		if _, done := out[raw]; done {
			continue
		}
		ref, err := ParseRef(raw)
		if err != nil {
			return nil, err
		}
		b, ok := backends[ref.Store]
		if !ok {
			r, err := s.Store.GetSecretStoreByName(ctx, ref.Store)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: no secret store %q", errdefs.ErrNotFound, ref.Store)
			}
			if err != nil {
				return nil, err
			}
			var st Store
			if b, st, err = s.backend(r); err != nil {
				return nil, err
			}
			if len(st.Environments) > 0 && !slices.Contains(st.Environments, env) {
				return nil, fmt.Errorf("%w: the secret store %s may not be used on environment %s",
					errdefs.ErrPermissionDenied, ref.Store, env)
			}
			backends[ref.Store] = b
		}
		v, err := b.get(ctx, ref.Path, ref.Key)
		if err != nil {
			return nil, fmt.Errorf("secret store %s, %s: %w", ref.Store, ref.Path, err)
		}
		out[raw] = v
	}
	return out, nil
}

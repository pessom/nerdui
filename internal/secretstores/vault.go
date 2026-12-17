// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package secretstores

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/containerd/errdefs"
)

// vault reads secrets from a KV secrets engine of HashiCorp Vault or OpenBao, signing in with a
// token or AppRole.
type vault struct {
	settings Settings
	creds    Credentials
	client   *http.Client
	token    string
}

func (v *vault) mount() string {
	if v.settings.Mount == "" {
		return "secret"
	}
	return v.settings.Mount
}

// do sends a request and decodes a JSON answer into out.
func (v *vault) do(ctx context.Context, method, path, token string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.settings.Address+"/v1/"+path, r)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("X-Vault-Token", token)
	}
	if v.settings.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.settings.Namespace)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errdefs.ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(data, &e)
		msg := strings.Join(e.Errors, "; ")
		if msg == "" {
			msg = resp.Status
		}
		switch resp.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("%w: not found in Vault", errdefs.ErrNotFound)
		case http.StatusForbidden, http.StatusUnauthorized:
			return fmt.Errorf("%w: Vault: %s", errdefs.ErrPermissionDenied, msg)
		}
		return fmt.Errorf("the Vault API answered %s: %s", resp.Status, msg)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// login returns a token: the configured one, or one from AppRole.
func (v *vault) login(ctx context.Context) (string, error) {
	if v.token != "" {
		return v.token, nil
	}
	if v.settings.Auth != "approle" {
		v.token = v.creds.Token
		return v.token, nil
	}
	mount := v.settings.AppRoleMount
	if mount == "" {
		mount = "approle"
	}
	var out struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if err := v.do(ctx, http.MethodPost, "auth/"+mount+"/login", "",
		map[string]string{"role_id": v.settings.RoleID, "secret_id": v.creds.SecretID}, &out); err != nil {
		return "", fmt.Errorf("AppRole sign-in: %w", err)
	}
	if out.Auth.ClientToken == "" {
		return "", fmt.Errorf("AppRole sign-in: no token")
	}
	v.token = out.Auth.ClientToken
	return v.token, nil
}

func (v *vault) check(ctx context.Context) error {
	token, err := v.login(ctx)
	if err != nil {
		return err
	}
	return v.do(ctx, http.MethodGet, "auth/token/lookup-self", token, nil, nil)
}

// escapePath escapes each segment of a secret's path.
func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func (v *vault) get(ctx context.Context, path, key string) (string, error) {
	if key == "" {
		return "", fmt.Errorf("%w: a Vault reference needs #<key>", errdefs.ErrInvalidArgument)
	}
	token, err := v.login(ctx)
	if err != nil {
		return "", err
	}
	var data map[string]any
	if v.settings.KVVersion == 1 {
		var out struct {
			Data map[string]any `json:"data"`
		}
		if err := v.do(ctx, http.MethodGet, v.mount()+"/"+escapePath(path), token, nil, &out); err != nil {
			return "", err
		}
		data = out.Data
	} else {
		var out struct {
			Data struct {
				Data map[string]any `json:"data"`
			} `json:"data"`
		}
		if err := v.do(ctx, http.MethodGet, v.mount()+"/data/"+escapePath(path), token, nil, &out); err != nil {
			return "", err
		}
		data = out.Data.Data
	}
	val, ok := data[key]
	if !ok {
		return "", fmt.Errorf("%w: the secret has no key %q", errdefs.ErrNotFound, key)
	}
	if s, ok := val.(string); ok {
		return s, nil
	}
	b, err := json.Marshal(val)
	return string(b), err
}

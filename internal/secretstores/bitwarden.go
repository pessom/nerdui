// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package secretstores

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/containerd/errdefs"
)

// Bitwarden Secrets Manager with a machine account's access token, as Bitwarden's SDK does it
// (crates bitwarden-core and bitwarden-crypto): the token signs in and carries the key that
// opens the organization's key, which opens the secrets.

const (
	bitwardenIdentity = "https://identity.bitwarden.com"
	bitwardenAPI      = "https://api.bitwarden.com"
)

// accessToken is a parsed access token: 0.<client id>.<client secret>:<base64 key>.
type accessToken struct {
	clientID, clientSecret string
	key                    []byte // 16 bytes
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func parseAccessToken(s string) (accessToken, error) {
	bad := fmt.Errorf("%w: a Bitwarden access token looks like 0.<id>.<secret>:<key>", errdefs.ErrInvalidArgument)
	left, keyPart, ok := strings.Cut(strings.TrimSpace(s), ":")
	parts := strings.Split(left, ".")
	if !ok || len(parts) != 3 || parts[0] != "0" || !uuidRe.MatchString(parts[1]) || parts[2] == "" {
		return accessToken{}, bad
	}
	key, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(keyPart, "="))
	if err != nil || len(key) != 16 {
		return accessToken{}, bad
	}
	return accessToken{clientID: parts[1], clientSecret: parts[2], key: key}, nil
}

// symmetricKey is an AES-256-CBC key with an HMAC-SHA256 key.
type symmetricKey struct{ enc, mac []byte }

// stretch derives the key of an access token: HMAC-SHA256 keyed with "bitwarden-accesstoken"
// as the pseudorandom key, then HKDF-Expand with "sm-access-token" to 64 bytes.
func (t accessToken) stretch() (symmetricKey, error) {
	m := hmac.New(sha256.New, []byte("bitwarden-accesstoken"))
	m.Write(t.key)
	okm, err := hkdf.Expand(sha256.New, m.Sum(nil), "sm-access-token", 64)
	if err != nil {
		return symmetricKey{}, err
	}
	return symmetricKey{enc: okm[:32], mac: okm[32:]}, nil
}

// decrypt opens an EncString of type 2: "2.<iv>|<data>|<mac>", AES-256-CBC with PKCS#7 and an
// HMAC-SHA256 over iv||data.
func (k symmetricKey) decrypt(s string) ([]byte, error) {
	typ, rest, ok := strings.Cut(s, ".")
	if !ok || typ != "2" {
		return nil, errors.New("unsupported encryption (only type 2 is)")
	}
	parts := strings.Split(rest, "|")
	if len(parts) != 3 {
		return nil, errors.New("malformed encrypted string")
	}
	var raw [3][]byte
	for i, p := range parts {
		b, err := base64.StdEncoding.DecodeString(p)
		if err != nil {
			return nil, errors.New("malformed encrypted string")
		}
		raw[i] = b
	}
	iv, data, mac := raw[0], raw[1], raw[2]
	m := hmac.New(sha256.New, k.mac)
	m.Write(iv)
	m.Write(data)
	if !hmac.Equal(m.Sum(nil), mac) {
		return nil, errors.New("wrong key or damaged data")
	}
	if len(iv) != aes.BlockSize || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("malformed encrypted string")
	}
	block, err := aes.NewCipher(k.enc)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(out) {
		return nil, errors.New("wrong padding")
	}
	return out[:len(out)-pad], nil
}

type bitwarden struct {
	settings Settings
	creds    Credentials
	client   *http.Client

	bearer string
	org    symmetricKey
}

func (b *bitwarden) urls() (identity, api string) {
	identity, api = b.settings.IdentityURL, b.settings.APIURL
	if identity == "" {
		identity = bitwardenIdentity
	}
	if api == "" {
		api = bitwardenAPI
	}
	return identity, api
}

// login signs in with the access token and opens the organization's key.
func (b *bitwarden) login(ctx context.Context) error {
	if b.bearer != "" {
		return nil
	}
	t, err := parseAccessToken(b.creds.AccessToken)
	if err != nil {
		return err
	}
	identity, _ := b.urls()
	form := url.Values{
		"scope": {"api.secrets"}, "client_id": {t.clientID}, "client_secret": {t.clientSecret},
		"grant_type": {"client_credentials"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, identity+"/connect/token", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	req.Header.Set("Accept", "application/json")
	var out struct {
		AccessToken      string `json:"access_token"`
		EncryptedPayload string `json:"encrypted_payload"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	status, err := b.send(req, &out)
	if err != nil {
		return fmt.Errorf("sign-in: %w", err)
	}
	if status/100 != 2 || out.AccessToken == "" {
		msg := out.ErrorDescription
		if msg == "" {
			msg = out.Error
		}
		if msg == "" {
			msg = http.StatusText(status)
		}
		return fmt.Errorf("%w: Bitwarden sign-in: %s", errdefs.ErrPermissionDenied, msg)
	}
	key, err := t.stretch()
	if err != nil {
		return err
	}
	payload, err := key.decrypt(out.EncryptedPayload)
	if err != nil {
		return fmt.Errorf("sign-in to Bitwarden: the organization's key: %w", err)
	}
	var p struct {
		EncryptionKey string `json:"encryptionKey"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf("sign-in to Bitwarden: %w", err)
	}
	org, err := base64.StdEncoding.DecodeString(p.EncryptionKey)
	if err != nil || len(org) != 64 {
		return errors.New("sign-in to Bitwarden: unsupported organization key")
	}
	b.bearer, b.org = out.AccessToken, symmetricKey{enc: org[:32], mac: org[32:]}
	return nil
}

func (b *bitwarden) send(req *http.Request, out any) (int, error) {
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errdefs.ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if len(data) > 0 {
		_ = json.Unmarshal(data, out)
	}
	return resp.StatusCode, nil
}

func (b *bitwarden) check(ctx context.Context) error { return b.login(ctx) }

// get returns a field of the secret whose ID is path: its value (default), note or key.
func (b *bitwarden) get(ctx context.Context, path, key string) (string, error) {
	if !uuidRe.MatchString(path) {
		return "", fmt.Errorf("%w: a Bitwarden reference names the secret's ID: secret://<store>/<id>", errdefs.ErrInvalidArgument)
	}
	if err := b.login(ctx); err != nil {
		return "", err
	}
	_, api := b.urls()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/secrets/"+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+b.bearer)
	req.Header.Set("Accept", "application/json")
	var out struct {
		Key   string `json:"key"`
		Value string `json:"value"`
		Note  string `json:"note"`
	}
	status, err := b.send(req, &out)
	switch {
	case err != nil:
		return "", err
	case status == http.StatusNotFound:
		return "", fmt.Errorf("%w: no such secret, or the machine account cannot read it", errdefs.ErrNotFound)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "", fmt.Errorf("%w: Bitwarden refused to read the secret", errdefs.ErrPermissionDenied)
	case status/100 != 2:
		return "", fmt.Errorf("the Bitwarden API answered %d", status)
	}
	field := out.Value
	switch key {
	case "", "value":
	case "note":
		field = out.Note
	case "key":
		field = out.Key
	default:
		return "", fmt.Errorf("%w: a Bitwarden secret has value, note and key", errdefs.ErrInvalidArgument)
	}
	plain, err := b.org.decrypt(field)
	if err != nil {
		return "", fmt.Errorf("decrypt the secret: %w", err)
	}
	return string(plain), nil
}

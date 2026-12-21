// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// APIError is an error answer of the API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status))
	}
	return e.Message
}

// Client calls one nerdui server.
type Client struct {
	base  *url.URL // with the trailing slash
	token string
	http  *http.Client
	// UserAgent identifies the client in the server's audit log.
	UserAgent string
}

// NewClient returns a client of a server; token may be empty for sign-in calls.
func NewClient(server, token string, insecure bool, caCert string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("server %q: want an http:// or https:// URL", server)
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	u.RawQuery, u.Fragment = "", ""
	tlsConf := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		tlsConf.InsecureSkipVerify = true //nolint:gosec // G402: asked for with --insecure
	}
	if caCert != "" {
		pem, err := os.ReadFile(caCert) //nolint:gosec // G304: a file the user named
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s: no PEM certificate", caCert)
		}
		tlsConf.RootCAs = pool
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsConf
	return &Client{base: u, token: token, http: &http.Client{Transport: tr}}, nil
}

// sameServer reports whether a link is on this client's server (scheme and host).
func (c *Client) sameServer(link string) bool {
	u, err := url.Parse(link)
	return err == nil && u.Scheme == c.base.Scheme && u.Host == c.base.Host
}

// URL resolves a path relative to the server's root ("api/v1/…", "device?code=…").
func (c *Client) URL(path string, q url.Values) string {
	ref, _ := url.Parse(strings.TrimPrefix(path, "/"))
	u := c.base.ResolveReference(ref)
	if len(q) > 0 {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func (c *Client) header(h http.Header) {
	if c.token != "" {
		h.Set("Authorization", "Bearer "+c.token)
	}
	if c.UserAgent != "" {
		h.Set("User-Agent", c.UserAgent)
	}
}

// Raw sends a request and returns the response when it succeeded (2xx); the caller closes it.
func (c *Client) Raw(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		enc, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(enc)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL(path, q), rd)
	if err != nil {
		return nil, err
	}
	c.header(req.Header)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, readError(resp)
	}
	return resp, nil
}

func readError(resp *http.Response) error {
	e := &APIError{Status: resp.StatusCode}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var env struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if json.Unmarshal(b, &env) == nil && env.Error.Code != "" {
		e.Code, e.Message = env.Error.Code, env.Error.Message
	} else if s := strings.TrimSpace(string(b)); s != "" && len(s) < 300 {
		e.Message = s
	}
	if e.Status == http.StatusUnauthorized && e.Message != "" {
		e.Message += " (sign in again with nerduictl login)"
	}
	return e
}

// Do sends a request with a JSON body and decodes a JSON answer into out (when not nil).
func (c *Client) Do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	resp, err := c.Raw(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// streamMessage is the envelope of the API's WebSocket text frames (ADR-0007).
type streamMessage struct {
	Type  string          `json:"type"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Dial opens a WebSocket of the API.
func (c *Client) Dial(ctx context.Context, path string, q url.Values) (*websocket.Conn, error) {
	u := c.URL(path, q)
	u = "ws" + strings.TrimPrefix(u, "http")
	h := http.Header{}
	c.header(h)
	conn, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: h})
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		if resp != nil && resp.StatusCode >= 300 {
			if apiErr := readError(resp); apiErr != nil {
				return nil, apiErr
			}
		}
		return nil, err
	}
	conn.SetReadLimit(16 << 20)
	return conn, nil
}

// readStream calls fn with the data of each message until "end"; an "error" message is
// returned as an error.
func readStream(ctx context.Context, conn *websocket.Conn, fn func(json.RawMessage) error) error {
	for {
		typ, b, err := conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return nil
			}
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var m streamMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		switch m.Type {
		case "end":
			return nil
		case "error":
			if m.Error != nil {
				return &APIError{Code: m.Error.Code, Message: m.Error.Message}
			}
			return errors.New("stream failed")
		case "data":
			if err := fn(m.Data); err != nil {
				return err
			}
		}
	}
}

// pollWait is how long sign-in polls wait between requests.
var pollWait = func(d time.Duration) { time.Sleep(d) }

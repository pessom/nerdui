// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/secretstores"
)

// SecretsPath is where an agent asks the server for the values of secret references (#36,
// ADR-0079): the server keeps the stores and their credentials.
const SecretsPath = "/secrets/resolve"

// maxRefs bounds the references of one request.
const maxRefs = 256

// SecretsRequest asks for the values of references.
type SecretsRequest struct {
	Refs []string `json:"refs"`
}

// SecretsResponse has the values by reference.
type SecretsResponse struct {
	Values map[string]string `json:"values"`
}

// ResolveSecrets replaces the secret references among vars with their values, asking the server
// through the tunnel; use with runtime.WithSecrets. Without a connection it fails: the stack
// cannot be deployed until the server is reachable.
func (o *Outbox) ResolveSecrets(ctx context.Context, vars map[string]string) (map[string]string, error) {
	var refs []string
	for _, v := range vars {
		if secretstores.IsRef(v) && !slices.Contains(refs, v) {
			refs = append(refs, v)
		}
	}
	if len(refs) == 0 {
		return vars, nil
	}
	o.mu.Lock()
	session := o.session
	o.mu.Unlock()
	if session == nil {
		return nil, fmt.Errorf("%w: secret references need the server, which is unreachable", errdefs.ErrUnavailable)
	}
	client := &http.Client{
		Timeout: reportTimeout,
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) { return session.Open() },
		},
	}
	body, _ := json.Marshal(SecretsRequest{Refs: refs})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://server"+SecretsPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: ask the server for secrets: %w", errdefs.ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxReport))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("secrets: the server answered %s: %s", resp.Status, errorMessage(data))
	}
	var out SecretsResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	res := maps.Clone(vars)
	for k, v := range res {
		if secretstores.IsRef(v) {
			val, ok := out.Values[v]
			if !ok {
				return nil, fmt.Errorf("secrets: the server sent no value for %s", k)
			}
			res[k] = val
		}
	}
	return res, nil
}

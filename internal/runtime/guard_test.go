// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var errGuard = errors.New("denied by the guard")

// guarded returns a client whose guard records deployments and refuses them.
func guarded(seen *[]Deployment) *Client {
	return New("/nonexistent/containerd.sock", "default", WithGuard(func(_ context.Context, d Deployment) error {
		*seen = append(*seen, d)
		return errGuard
	}), WithComposeVars(func(context.Context, string) (map[string]string, error) {
		return map[string]string{"TAG": "1.27"}, nil
	}))
}

func TestGuardPullAndCreate(t *testing.T) {
	var seen []Deployment
	c := guarded(&seen)
	ctx := context.Background()
	if err := c.Images().Pull(ctx, "default", "alpine:3", PullOptions{}, io.Discard); !errors.Is(err, errGuard) {
		t.Fatalf("pull: %v", err)
	}
	if _, err := c.Containers().Create(ctx, "default", CreateSpec{Image: "nginx", Privileged: true}, false, io.Discard); !errors.Is(err, errGuard) {
		t.Fatalf("create: %v", err)
	}
	if len(seen) != 2 || !slices.Equal(seen[0].Images, []string{"alpine:3"}) || seen[0].Container != nil ||
		!slices.Equal(seen[1].Images, []string{"nginx"}) || seen[1].Container == nil || !seen[1].Container.Privileged {
		t.Fatalf("deployments: %+v", seen)
	}
}

func TestGuardCompose(t *testing.T) {
	dir := t.TempDir()
	compose := "services:\n" +
		"  web:\n    image: nginx:${TAG}\n" +
		"  app:\n    build: .\n    image: local/app\n" +
		"  db:\n    image: postgres:17\n" +
		"  cache:\n    image: nginx:${TAG}\n"
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	var seen []Deployment
	cc := clientCompose{guarded(&seen)}
	ctx := context.Background()
	for _, op := range []string{ComposeDown, ComposeStart, ComposeStop, ComposeRestart} {
		if err := cc.checkCompose(ctx, "default", "shop", dir, op, ComposeOptions{}, map[string]string{"TAG": "1.27"}); err != nil {
			t.Fatalf("%s is not checked: %v", op, err)
		}
	}
	if err := cc.checkCompose(ctx, "default", "shop", dir, ComposeUp, ComposeOptions{}, map[string]string{"TAG": "1.27"}); !errors.Is(err, errGuard) {
		t.Fatalf("up: %v", err)
	}
	// Built images come from the host; the variables of the stack are applied.
	if len(seen) != 1 || !slices.Equal(seen[0].Images, []string{"nginx:1.27", "postgres:17"}) || seen[0].Project == nil {
		t.Fatalf("up: %+v", seen)
	}
	if err := cc.checkCompose(ctx, "default", "shop", dir, ComposePull, ComposeOptions{Services: []string{"db"}}, nil); !errors.Is(err, errGuard) {
		t.Fatalf("pull: %v", err)
	}
	if d := seen[1]; !slices.Equal(d.Images, []string{"postgres:17"}) || d.Project != nil || !slices.Equal(d.Services, []string{"db"}) {
		t.Fatalf("pull: %+v", d)
	}
	// Without a guard nothing is loaded.
	if err := (clientCompose{New("", "default")}).checkCompose(ctx, "default", "shop", t.TempDir(), ComposeUp, ComposeOptions{}, nil); err != nil {
		t.Fatal(err)
	}
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/containerd/errdefs"
)

func TestGroupDeployRequest(t *testing.T) {
	ok := GroupDeployRequest{Stack: " web ", Compose: "services: {}"}
	if err := ok.normalize(); err != nil || ok.Stack != "web" || ok.Parallel != 1 {
		t.Fatalf("normalize = %+v, %v", ok, err)
	}
	for name, bad := range map[string]GroupDeployRequest{
		"stack":     {Stack: "Web App", Compose: "x"},
		"compose":   {Stack: "web", Compose: " "},
		"namespace": {Stack: "web", Compose: "x", Namespace: "a/b"},
		"parallel":  {Stack: "web", Compose: "x", Parallel: 11},
		"retries":   {Stack: "web", Compose: "x", Retries: 6},
	} {
		if err := bad.normalize(); !errdefs.IsInvalidArgument(err) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestForEachLimits(t *testing.T) {
	var running, peak atomic.Int32
	var mu sync.Mutex
	var done []string
	forEach(context.Background(), []string{"a", "b", "c", "d", "e"}, 2, func(s string) {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		running.Add(-1)
		mu.Lock()
		done = append(done, s)
		mu.Unlock()
	})
	if len(done) != 5 || peak.Load() > 2 {
		t.Fatalf("done %v, peak %d", done, peak.Load())
	}
}

func TestGroupDeployRetry(t *testing.T) {
	defer func(d time.Duration) { deployRetryDelay = d }(deployRetryDelay)
	deployRetryDelay = 0
	d := &groupDeploy{req: GroupDeployRequest{Retries: 2}, out: io.Discard}
	calls := 0
	err := d.retry(context.Background(), "edge", func(context.Context, string) error {
		calls++
		if calls < 3 {
			return errors.New("offline")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("transient: err %v after %d calls", err, calls)
	}
	calls = 0
	err = d.retry(context.Background(), "edge", func(context.Context, string) error {
		calls++
		return errPermanent{errors.New("invalid compose")}
	})
	if err == nil || calls != 1 {
		t.Fatalf("permanent: err %v after %d calls", err, calls)
	}
	calls = 0
	if err := d.retry(context.Background(), "edge", func(context.Context, string) error {
		calls++
		return errors.New("still down")
	}); err == nil || calls != 3 {
		t.Fatalf("exhausted: err %v after %d calls", err, calls)
	}
}

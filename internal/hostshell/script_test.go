// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package hostshell

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRunScript(t *testing.T) {
	var out bytes.Buffer
	code, err := RunScript(context.Background(), "echo hello; echo oops >&2; exit 3", &out)
	if err != nil || code != 3 || !strings.Contains(out.String(), "hello") || !strings.Contains(out.String(), "oops") {
		t.Fatalf("RunScript = %d, %v, %q", code, err, out.String())
	}
	out.Reset()
	if code, err := RunScript(context.Background(), `test -n "$HOME" && echo "$PATH"`, &out); err != nil || code != 0 ||
		!strings.Contains(out.String(), "/usr/bin") {
		t.Fatalf("environment = %d, %v, %q", code, err, out.String())
	}

	// A timeout kills the script and what it started.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = RunScript(ctx, "sleep 30 & sleep 30", &bytes.Buffer{})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("timeout = %v after %s", err, time.Since(start))
	}
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package hostshell

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The shell runs in a terminal of the asked size and reports its exit code.
func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out syncBuffer
	in := strings.NewReader("stty size; echo marker-$((40+2)); exit 3\n")
	code, err := Run(ctx, TermSize{Cols: 100, Rows: 30}, in, &out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 || !strings.Contains(out.String(), "30 100") || !strings.Contains(out.String(), "marker-42") {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
}

// Ending the context kills the shell and what it started.
func TestRunCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r, w := ioPipe()
	defer w.Close() //nolint:errcheck // test
	done := make(chan struct{})
	go func() {
		_, _ = Run(ctx, TermSize{}, r, &syncBuffer{}, nil)
		close(done)
	}()
	_, _ = w.Write([]byte("sleep 1000\n"))
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the shell outlived its session")
	}
}

func ioPipe() (*io.PipeReader, *io.PipeWriter) { return io.Pipe() }

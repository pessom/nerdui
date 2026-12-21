// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build windows

package cli

import (
	"context"
	"os"
	"time"

	"golang.org/x/term"
)

// watchResize polls the console's size: Windows has no SIGWINCH.
func watchResize(ctx context.Context, tty *os.File, fn func(cols, rows int)) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		w0, h0, _ := term.GetSize(int(tty.Fd()))
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if w, h, err := term.GetSize(int(tty.Fd())); err == nil && (w != w0 || h != h0) {
					w0, h0 = w, h
					fn(w, h)
				}
			}
		}
	}()
	return cancel
}

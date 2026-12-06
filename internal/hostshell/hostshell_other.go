// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package hostshell

import (
	"context"
	"fmt"
	"io"

	"github.com/containerd/errdefs"
)

// TermSize is a terminal's size in characters.
type TermSize struct{ Cols, Rows uint16 }

// Run is only available on Linux.
func Run(context.Context, TermSize, io.Reader, io.Writer, <-chan TermSize) (int, error) {
	return -1, fmt.Errorf("%w: the host shell needs Linux", errdefs.ErrNotImplemented)
}

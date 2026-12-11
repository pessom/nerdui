// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !unix

package hostshell

import (
	"context"
	"fmt"
	"io"

	"github.com/containerd/errdefs"
)

// RunScript is only available on Unix hosts.
func RunScript(context.Context, string, io.Writer) (int, error) {
	return -1, fmt.Errorf("%w: scripts on the host need Linux", errdefs.ErrNotImplemented)
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"os/exec"

	"github.com/pessom/nerdui/internal/hostroot"
)

// hostCommand runs a binary of the host (nerdctl, buildctl, CNI plugins) by its host path:
// chrooted into the host root when nerdui runs in a container, so it sees the host's
// configuration, plugins and tools (#145, ADR-0084).
func hostCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // G204: host binaries with arguments validated by the callers
	hostroot.Apply(cmd)
	return cmd
}

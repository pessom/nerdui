// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"io"
)

// Files inside a running container (#21, ADR-0064). nerdui runs on the host (ADR-0003) and
// reaches the container's filesystem, with its volumes, through /proc/<pid>/root; paths are
// resolved as inside the container, without leaving it (container_files_linux.go).

// MaxUploadBytes limits one uploaded file.
const MaxUploadBytes = 2 << 30

// ContainerFiles browses and changes the files of a running container.
type ContainerFiles interface {
	List(ctx context.Context, namespace, id, dir string) (entries []VolumeEntry, truncated bool, err error)
	Preview(ctx context.Context, namespace, id, file string) (VolumeFile, error)
	Download(ctx context.Context, namespace, id, target string) (VolumeDownload, error)
	// Upload writes a regular file named name into dir, replacing a regular file of that name.
	Upload(ctx context.Context, namespace, id, dir, name string, r io.Reader) (int64, error)
}

// Files returns the file access of the client's containers.
func (cc clientContainers) Files() ContainerFiles { return containerFiles(cc) }

type containerFiles clientContainers

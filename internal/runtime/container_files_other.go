// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package runtime

import (
	"context"
	"fmt"
	"io"

	"github.com/containerd/errdefs"
)

var errNoContainerFiles = fmt.Errorf("%w: container files need Linux", errdefs.ErrNotImplemented)

func (containerFiles) List(context.Context, string, string, string) ([]VolumeEntry, bool, error) {
	return nil, false, errNoContainerFiles
}

func (containerFiles) Preview(context.Context, string, string, string) (VolumeFile, error) {
	return VolumeFile{}, errNoContainerFiles
}

func (containerFiles) Download(context.Context, string, string, string) (VolumeDownload, error) {
	return VolumeDownload{}, errNoContainerFiles
}

func (containerFiles) Upload(context.Context, string, string, string, string, io.Reader) (int64, error) {
	return 0, errNoContainerFiles
}

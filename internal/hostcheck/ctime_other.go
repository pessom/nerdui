// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !linux

package hostcheck

import (
	"os"
	"time"
)

// changeTime is unknown outside Linux; the modification time alone counts.
func changeTime(os.FileInfo) time.Time { return time.Time{} }

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package hostcheck

import (
	"os"
	"syscall"
	"time"
)

// changeTime returns the inode change time; zero when unknown.
func changeTime(fi os.FileInfo) time.Time {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}
	}
	return time.Unix(st.Ctim.Sec, st.Ctim.Nsec) //nolint:unconvert // int32 on some platforms
}

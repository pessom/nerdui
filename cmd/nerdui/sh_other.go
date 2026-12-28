// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !unix

package main

// runShell is not supported: the image is Linux.
func runShell([]string) error { return errShellSyntax }

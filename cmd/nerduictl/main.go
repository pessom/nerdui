// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Command nerduictl is the command-line client of nerdui (#88, ADR-0080).
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/pessom/nerdui/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Main(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

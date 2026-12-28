// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"strings"
)

// The image has no shell, but nerdctl runs healthchecks as `/bin/sh -c "<command>"` (compose
// converts the exec form). /bin/sh of the image is a link to nerdui (#145, ADR-0084) that runs
// a plain command: words without shell syntax.

// errShellSyntax is returned for commands that need a real shell.
var errShellSyntax = errors.New("the nerdui image has no shell: only a command with plain arguments can run")

// shellSyntax are the characters a plain command must not contain.
const shellSyntax = "|&;<>()$`\\\"'*?[]#~{}\n"

// shellWords returns the command of `sh -c <command>`.
func shellWords(args []string) ([]string, error) {
	if len(args) != 2 || args[0] != "-c" {
		return nil, errShellSyntax
	}
	if strings.ContainsAny(args[1], shellSyntax) {
		return nil, errShellSyntax
	}
	words := strings.Fields(args[1])
	if len(words) == 0 {
		return nil, errShellSyntax
	}
	return words, nil
}

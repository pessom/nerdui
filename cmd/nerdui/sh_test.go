// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"slices"
	"testing"
)

func TestShellWords(t *testing.T) {
	got, err := shellWords([]string{"-c", " /usr/local/bin/nerdui  healthcheck --tls=true "})
	if err != nil || !slices.Equal(got, []string{"/usr/local/bin/nerdui", "healthcheck", "--tls=true"}) {
		t.Fatalf("shellWords = %q, %v", got, err)
	}
	for _, args := range [][]string{
		nil,
		{"-l"},
		{"-c", ""},
		{"-c", "   "},
		{"-c", "nerdui healthcheck || exit 1"},
		{"-c", "curl $URL"},
		{"-c", "echo 'a b'"},
		{"-c", "a\nb"},
		{"-c", "a", "b"},
	} {
		if _, err := shellWords(args); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

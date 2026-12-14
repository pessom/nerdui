// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"slices"
	"testing"
)

func TestEnvKeys(t *testing.T) {
	got := envKeys("# comment\nA=1\n\nexport B = two\nA=again\nnot a pair\n  C=\n")
	if !slices.Equal(got, []string{"A", "B", "C"}) {
		t.Fatalf("envKeys = %v", got)
	}
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import "testing"

// Trivy's JSON report: findings of every target, most severe first, counted by severity.
func TestParseTrivy(t *testing.T) {
	rep, err := ParseTrivy([]byte(`{
  "Trivy": {"Version": "0.76.2"},
  "Results": [
    {"Target": "app (alpine 3.20)", "Type": "alpine", "Vulnerabilities": [
      {"VulnerabilityID": "CVE-2025-1", "PkgName": "libssl3", "InstalledVersion": "3.3.1", "FixedVersion": "3.3.2", "Severity": "HIGH", "Title": "ssl", "PrimaryURL": "https://avd/1"},
      {"VulnerabilityID": "CVE-2025-2", "PkgName": "busybox", "InstalledVersion": "1.36", "Severity": "LOW"}
    ]},
    {"Target": "usr/app/go.mod", "Type": "gomod", "Vulnerabilities": [
      {"VulnerabilityID": "GHSA-x", "PkgName": "golang.org/x/net", "InstalledVersion": "0.1", "FixedVersion": "0.2", "Severity": "CRITICAL"},
      {"VulnerabilityID": "CVE-2025-3", "PkgName": "y", "InstalledVersion": "1", "Severity": "weird"}
    ]},
    {"Target": "no findings", "Type": "debian"}
  ]
}`))
	if err != nil {
		t.Fatal(err)
	}
	c := rep.Counts
	if rep.Scanner != "trivy 0.76.2" || c.Critical != 1 || c.High != 1 || c.Low != 1 || c.Unknown != 1 || c.Fixable != 2 {
		t.Fatalf("report %+v", rep)
	}
	if len(rep.Findings) != 4 || rep.Findings[0].ID != "GHSA-x" || rep.Findings[0].Target != "usr/app/go.mod" ||
		rep.Findings[3].Severity != "UNKNOWN" {
		t.Fatalf("findings %+v", rep.Findings)
	}
	if _, err := ParseTrivy([]byte("not json")); err == nil {
		t.Error("garbage accepted")
	}
}

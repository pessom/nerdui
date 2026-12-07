// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/containerd/errdefs"
)

// Vulnerability scans of images (#48, ADR-0067): the image is saved to a tar archive and
// Trivy reads it in a temporary container; the scanner never gets the containerd socket.

// DefaultScannerImage is the Trivy image nerdui runs, pinned by digest.
const DefaultScannerImage = "docker.io/aquasec/trivy:0.76.2@sha256:8f6bb947dbc528902e11f2f5be52f7b519f6a39d5d148f41166f2040499768fb"

// ScannerNamespace holds the scanner's image, containers and cache volume.
const ScannerNamespace = "nerdui"

// scannerCacheVolume keeps Trivy's vulnerability database between scans.
const scannerCacheVolume = "nerdui-trivy-cache"

// maxScanOutput bounds Trivy's JSON report.
const maxScanOutput = 128 << 20

// ScanOptions configure a scan.
type ScanOptions struct {
	// Image is the scanner image; empty means DefaultScannerImage.
	Image string
	// TmpDir holds the image archive during the scan; it must be on a disk with room for it.
	TmpDir string
}

// Finding is one vulnerability of a package in an image. Keep in sync with api/openapi.yaml.
type Finding struct {
	ID        string `json:"id"`
	Severity  string `json:"severity"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed,omitempty"`
	Title     string `json:"title,omitempty"`
	URL       string `json:"url,omitempty"`
	// Target is where the package was found: the OS, or a lock file or binary.
	Target string `json:"target"`
	Type   string `json:"type,omitempty"`
}

// SeverityCounts counts findings by severity; Fixable those with a fixed version.
type SeverityCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Unknown  int `json:"unknown"`
	Fixable  int `json:"fixable"`
}

// ScanReport is the result of a scan.
type ScanReport struct {
	Image    string         `json:"image"`
	Digest   string         `json:"digest"`
	Scanner  string         `json:"scanner"`
	Counts   SeverityCounts `json:"counts"`
	Findings []Finding      `json:"findings"`
}

// severityOrder sorts findings, most severe first.
var severityOrder = map[string]int{"CRITICAL": 0, "HIGH": 1, "MEDIUM": 2, "LOW": 3, "UNKNOWN": 4}

// ParseTrivy reads Trivy's JSON report.
func ParseTrivy(b []byte) (ScanReport, error) {
	var r struct {
		Trivy struct {
			Version string `json:"Version"`
		} `json:"Trivy"`
		Results []struct {
			Target          string `json:"Target"`
			Type            string `json:"Type"`
			Vulnerabilities []struct {
				VulnerabilityID  string `json:"VulnerabilityID"`
				PkgName          string `json:"PkgName"`
				InstalledVersion string `json:"InstalledVersion"`
				FixedVersion     string `json:"FixedVersion"`
				Severity         string `json:"Severity"`
				Title            string `json:"Title"`
				PrimaryURL       string `json:"PrimaryURL"`
			} `json:"Vulnerabilities"`
		} `json:"Results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return ScanReport{}, fmt.Errorf("read the scanner's report: %w", err)
	}
	out := ScanReport{Scanner: "trivy " + r.Trivy.Version, Findings: []Finding{}}
	for _, res := range r.Results {
		for _, v := range res.Vulnerabilities {
			f := Finding{
				ID: v.VulnerabilityID, Severity: strings.ToUpper(v.Severity), Package: v.PkgName,
				Installed: v.InstalledVersion, Fixed: v.FixedVersion, Title: v.Title, URL: v.PrimaryURL,
				Target: res.Target, Type: res.Type,
			}
			switch f.Severity {
			case "CRITICAL":
				out.Counts.Critical++
			case "HIGH":
				out.Counts.High++
			case "MEDIUM":
				out.Counts.Medium++
			case "LOW":
				out.Counts.Low++
			default:
				f.Severity = "UNKNOWN"
				out.Counts.Unknown++
			}
			if f.Fixed != "" {
				out.Counts.Fixable++
			}
			out.Findings = append(out.Findings, f)
		}
	}
	sort.SliceStable(out.Findings, func(i, j int) bool {
		a, b := out.Findings[i], out.Findings[j]
		if severityOrder[a.Severity] != severityOrder[b.Severity] {
			return severityOrder[a.Severity] < severityOrder[b.Severity]
		}
		return a.ID < b.ID
	})
	return out, nil
}

// Scan scans an image of namespace for vulnerabilities with Trivy, writing the progress to
// out. The scanner image is pulled into ScannerNamespace when missing; its database is kept
// in a volume there.
func (ci clientImages) Scan(ctx context.Context, namespace, ref string, opts ScanOptions, out io.Writer) (ScanReport, error) {
	scanner := opts.Image
	if scanner == "" {
		scanner = DefaultScannerImage
	}
	list, err := ci.List(ctx, namespace)
	if err != nil {
		return ScanReport{}, err
	}
	var img *Image
	for i := range list {
		if list[i].Name == ref || list[i].Digest == ref {
			img = &list[i]
			break
		}
	}
	if img == nil {
		return ScanReport{}, fmt.Errorf("%w: image %q not found in namespace %s", errdefs.ErrNotFound, ref, namespace)
	}
	if img.Name == "" {
		return ScanReport{}, fmt.Errorf("%w: image %s has no name to save it by", errdefs.ErrFailedPrecondition, img.Digest)
	}

	if err := os.MkdirAll(opts.TmpDir, 0o700); err != nil {
		return ScanReport{}, err
	}
	dir, err := os.MkdirTemp(opts.TmpDir, "scan-")
	if err != nil {
		return ScanReport{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// The scanner reads the archive as its own user: the directory is read-only for it.
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // G302: read by the scanner
		return ScanReport{}, err
	}
	_, _ = fmt.Fprintf(out, "Saving %s…\r\n", img.Name)
	tarPath := filepath.Join(dir, "image.tar")
	f, err := os.OpenFile(tarPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644) //nolint:gosec // G302: read by the scanner
	if err != nil {
		return ScanReport{}, err
	}
	err = ci.Save(ctx, namespace, []string{img.Name}, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return ScanReport{}, fmt.Errorf("save %s for the scan: %w", img.Name, err)
	}

	if err := ci.ensureScanner(ctx, scanner, out); err != nil {
		return ScanReport{}, err
	}
	cfg := ci.c.nerdctlFor(ScannerNamespace)
	bin, global := ci.c.nerdctlInvocation(cfg)
	if _, err := exec.LookPath(bin); err != nil {
		return ScanReport{}, fmt.Errorf("%w: nerdctl binary %q not found", errdefs.ErrFailedPrecondition, bin)
	}
	global = append(global, "--cni-path="+cfg.CNIPath, "--cni-netconfpath="+cfg.CNINetConfPath)
	args := []string{"run", "--rm", "--pull=never",
		"--label", "nerdui.scanner=trivy",
		"-v", dir + ":/scan:ro",
		"-v", scannerCacheVolume + ":/root/.cache/trivy",
		scanner,
		"image", "--input", "/scan/image.tar", "--format", "json", "--scanners", "vuln",
		"--quiet", "--timeout", "15m", "--no-progress",
	}
	_, _ = fmt.Fprintf(out, "\x1b[1m$ nerdctl %s\x1b[0m\r\n", strings.Join(args, " "))
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, append(global, args...)...) //nolint:gosec // G204: fixed arguments, no shell
	cmd.Stdout = &limitedWriter{w: &stdout, n: maxScanOutput}
	cmd.Stderr = crlf{out}
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return ScanReport{}, fmt.Errorf("the scanner failed (exit code %d)", exit.ExitCode())
		}
		return ScanReport{}, fmt.Errorf("run the scanner: %w", err)
	}
	rep, err := ParseTrivy(stdout.Bytes())
	if err != nil {
		return ScanReport{}, err
	}
	rep.Image, rep.Digest = img.Name, img.Digest
	_, _ = fmt.Fprintf(out, "%d vulnerabilities: %d critical, %d high, %d medium, %d low, %d unknown; %d fixable\r\n",
		len(rep.Findings), rep.Counts.Critical, rep.Counts.High, rep.Counts.Medium, rep.Counts.Low, rep.Counts.Unknown, rep.Counts.Fixable)
	return rep, nil
}

// ensureScanner pulls the scanner image into ScannerNamespace when it is missing.
func (ci clientImages) ensureScanner(ctx context.Context, scanner string, out io.Writer) error {
	list, err := ci.List(ctx, ScannerNamespace)
	if err == nil {
		name, _, _ := strings.Cut(scanner, "@")
		for _, im := range list {
			if im.Name == scanner || im.Name == name {
				return nil
			}
		}
	}
	_, _ = fmt.Fprintf(out, "Pulling the scanner %s…\r\n", scanner)
	if err := ci.Pull(ctx, ScannerNamespace, scanner, PullOptions{}, out); err != nil {
		return fmt.Errorf("pull the scanner: %w", err)
	}
	return nil
}

// limitedWriter keeps the first n bytes and fails after them.
type limitedWriter struct {
	w io.Writer
	n int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, errors.New("the scanner's report is too large")
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

// crlf turns line feeds into the terminal's line ends for the job output.
type crlf struct{ w io.Writer }

func (c crlf) Write(p []byte) (int, error) {
	if _, err := c.w.Write(bytes.ReplaceAll(p, []byte("\n"), []byte("\r\n"))); err != nil {
		return 0, err
	}
	return len(p), nil
}

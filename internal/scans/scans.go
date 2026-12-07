// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package scans scans images for vulnerabilities and keeps the results (#48, ADR-0067).
package scans

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/authz"
	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/jobs"
	"github.com/pessom/nerdui/internal/runtime"
	"github.com/pessom/nerdui/internal/store/db"
)

// Keep is how many scans of an image are kept.
const Keep = 10

// Statuses of a scan.
const (
	StatusOK     = "ok"
	StatusFailed = "failed"
)

// Store is the database of scans; *db.Queries of the write connection implements it.
type Store interface {
	InsertImageScan(ctx context.Context, arg db.InsertImageScanParams) (int64, error)
	GetImageScan(ctx context.Context, arg db.GetImageScanParams) (db.ImageScan, error)
	ListImageScans(ctx context.Context, arg db.ListImageScansParams) ([]db.ListImageScansRow, error)
	PruneImageScans(ctx context.Context, arg db.PruneImageScansParams) error
}

// Service runs scans as jobs and keeps their results.
type Service struct {
	Store Store
	Jobs  *jobs.Manager
	// TmpDir holds image archives during scans (on nerdui's data disk).
	TmpDir string
	// Image is the scanner image; empty means runtime.DefaultScannerImage.
	Image  string
	Logger *slog.Logger
	Now    func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Scan is a stored scan. Keep in sync with api/openapi.yaml.
type Scan struct {
	ID        int64                  `json:"id"`
	Namespace string                 `json:"namespace"`
	Image     string                 `json:"image"`
	Digest    string                 `json:"digest"`
	ScannedAt time.Time              `json:"scannedAt"`
	Status    string                 `json:"status"`
	Error     string                 `json:"error,omitempty"`
	Scanner   string                 `json:"scanner,omitempty"`
	Counts    runtime.SeverityCounts `json:"counts"`
	User      string                 `json:"user,omitempty"`
	// Findings are only in a single scan, not in lists.
	Findings []runtime.Finding `json:"findings,omitempty"`
}

func fromRow(id int64, ns, image, digest string, at int64, status, errMsg, scanner string,
	c, h, m, l, u, f int64, user string) Scan {
	return Scan{
		ID: id, Namespace: ns, Image: image, Digest: digest, ScannedAt: time.UnixMilli(at).UTC(),
		Status: status, Error: errMsg, Scanner: scanner, User: user,
		Counts: runtime.SeverityCounts{Critical: int(c), High: int(h), Medium: int(m), Low: int(l), Unknown: int(u), Fixable: int(f)},
	}
}

// List returns the scans of a namespace, newest first, optionally of one image.
func (s *Service) List(ctx context.Context, namespace, image string) ([]Scan, error) {
	rows, err := s.Store.ListImageScans(ctx, db.ListImageScansParams{Namespace: namespace, Image: image})
	if err != nil {
		return nil, err
	}
	out := make([]Scan, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromRow(r.ID, r.Namespace, r.Image, r.Digest, r.ScannedAt, r.Status, r.Error, r.Scanner,
			r.Critical, r.High, r.Medium, r.Low, r.Unknown, r.Fixable, r.User))
	}
	return out, nil
}

// Get returns a scan with its findings.
func (s *Service) Get(ctx context.Context, namespace string, id int64) (Scan, error) {
	r, err := s.Store.GetImageScan(ctx, db.GetImageScanParams{ID: id, Namespace: namespace})
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, fmt.Errorf("%w: scan %d not found", errdefs.ErrNotFound, id)
	}
	if err != nil {
		return Scan{}, err
	}
	out := fromRow(r.ID, r.Namespace, r.Image, r.Digest, r.ScannedAt, r.Status, r.Error, r.Scanner,
		r.Critical, r.High, r.Medium, r.Low, r.Unknown, r.Fixable, r.User)
	out.Findings = []runtime.Finding{}
	if len(r.Findings) > 0 {
		zr, err := gzip.NewReader(bytes.NewReader(r.Findings))
		if err != nil {
			return Scan{}, fmt.Errorf("read findings of scan %d: %w", id, err)
		}
		if err := json.NewDecoder(zr).Decode(&out.Findings); err != nil {
			return Scan{}, fmt.Errorf("read findings of scan %d: %w", id, err)
		}
	}
	return out, nil
}

// record stores the result of a scan and keeps the newest Keep scans of the image.
func (s *Service) record(ctx context.Context, ns, image, digest, user string, rep runtime.ScanReport, scanErr error) error {
	row := db.InsertImageScanParams{
		Namespace: ns, Image: image, Digest: digest, ScannedAt: s.now().UnixMilli(), Status: StatusOK,
		Scanner: rep.Scanner, User: user,
		Critical: int64(rep.Counts.Critical), High: int64(rep.Counts.High), Medium: int64(rep.Counts.Medium),
		Low: int64(rep.Counts.Low), Unknown: int64(rep.Counts.Unknown), Fixable: int64(rep.Counts.Fixable),
		Findings: []byte{},
	}
	if scanErr != nil {
		row.Status, row.Error = StatusFailed, scanErr.Error()
	} else {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		if err := json.NewEncoder(zw).Encode(rep.Findings); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		row.Findings = b.Bytes()
	}
	ctx = context.WithoutCancel(ctx)
	if _, err := s.Store.InsertImageScan(ctx, row); err != nil {
		return err
	}
	return s.Store.PruneImageScans(ctx, db.PruneImageScansParams{Namespace: ns, Image: image, Keep: Keep})
}

// scanOne scans an image and records the result, also a failure.
func (s *Service) scanOne(ctx context.Context, env *environment.Environment, ns, ref, user string, out io.Writer) (runtime.ScanReport, error) {
	rep, err := env.Runtime.Images().Scan(ctx, ns, ref, runtime.ScanOptions{Image: s.Image, TmpDir: s.TmpDir}, out)
	image, digest := rep.Image, rep.Digest
	if image == "" {
		image = ref
	}
	if ctx.Err() != nil {
		return rep, err // canceled: nothing to record
	}
	if rerr := s.record(ctx, ns, image, digest, user, rep, err); rerr != nil && err == nil {
		err = rerr
	}
	return rep, err
}

// ScanImage scans an image and records the result (#55: safe automatic updates).
func (s *Service) ScanImage(ctx context.Context, env *environment.Environment, ns, ref, user string, out io.Writer) (runtime.ScanReport, error) {
	return s.scanOne(ctx, env, ns, ref, user, out)
}

// Start scans one image of a namespace as a job.
func (s *Service) Start(env *environment.Environment, ns, ref, user string) (jobs.Job, error) {
	return s.Jobs.Start(jobs.Spec{
		Kind: "image.scan", Title: "Scan " + ref, Environment: env.ID, Namespace: ns,
		Resource: "env/" + env.ID + "/ns/" + ns + "/image-scan/" + ref,
		Action:   string(authz.ImagesWrite), User: user,
	}, func(ctx context.Context, out *jobs.Output) error {
		rep, err := s.scanOne(ctx, env, ns, ref, user, out)
		if err == nil {
			out.SetResult("critical", fmt.Sprint(rep.Counts.Critical))
			out.SetResult("high", fmt.Sprint(rep.Counts.High))
		}
		return err
	})
}

// StartAll scans every named image of a namespace as one job.
func (s *Service) StartAll(env *environment.Environment, ns, user string) (jobs.Job, error) {
	return s.Jobs.Start(jobs.Spec{
		Kind: "images.scan", Title: "Scan the images of " + ns, Environment: env.ID, Namespace: ns,
		Resource: "env/" + env.ID + "/ns/" + ns + "/image-scan",
		Action:   string(authz.ImagesWrite), User: user,
	}, func(ctx context.Context, out *jobs.Output) error {
		return s.ScanAll(ctx, env, ns, user, out)
	})
}

// ScanAll scans every named image of a namespace once per digest, going on after failures;
// schedules run it too. It fails when any scan failed.
func (s *Service) ScanAll(ctx context.Context, env *environment.Environment, ns, user string, out io.Writer) error {
	list, err := env.Runtime.Images().List(ctx, ns)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var failed []string
	n := 0
	for _, im := range list {
		if im.Name == "" || seen[im.Digest] {
			continue
		}
		seen[im.Digest] = true
		n++
		_, _ = fmt.Fprintf(out, "\r\n\x1b[1m== %s\x1b[0m\r\n", im.Name)
		if _, err := s.scanOne(ctx, env, ns, im.Name, user, out); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_, _ = fmt.Fprintf(out, "\x1b[31m%s: %v\x1b[0m\r\n", im.Name, err)
			failed = append(failed, im.Name)
		}
	}
	_, _ = fmt.Fprintf(out, "\r\nScanned %d images, %d failed.\r\n", n, len(failed))
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d scans failed: %s", len(failed), n, strings.Join(failed, ", "))
	}
	return nil
}

// WriteCSV writes a scan's findings as CSV.
func WriteCSV(w io.Writer, sc Scan) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"image", "digest", "severity", "id", "package", "installed", "fixed", "target", "title", "url"})
	for _, f := range sc.Findings {
		_ = cw.Write([]string{sc.Image, sc.Digest, f.Severity, f.ID, f.Package, f.Installed, f.Fixed, f.Target, csvSafe(f.Title), f.URL})
	}
	cw.Flush()
	return cw.Error()
}

// csvSafe keeps a spreadsheet from reading text as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

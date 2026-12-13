// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package gitstacks

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/stacks"
	"github.com/pessom/nerdui/internal/store/db"
)

// Window is a change window of a Git stack (#92, ADR-0074): automatic deploys happen only on
// Days (0 Sunday … 6 Saturday) from Start to End, "HH:MM" in the server's time zone. An End
// before Start runs past midnight into the next day; equal times allow the whole day.
type Window = stacks.GitWindow

func parseClock(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%w: time %q: use HH:MM", errdefs.ErrInvalidArgument, s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// windowParams checks a window; nil clears it.
func windowParams(name string, w *Window) (db.SetGitStackWindowParams, error) {
	p := db.SetGitStackWindowParams{Name: name}
	if w == nil {
		return p, nil
	}
	if len(w.Days) == 0 {
		return p, fmt.Errorf("%w: a change window needs at least one day", errdefs.ErrInvalidArgument)
	}
	for _, d := range w.Days {
		if d < 0 || d > 6 {
			return p, fmt.Errorf("%w: days are 0 (Sunday) to 6 (Saturday)", errdefs.ErrInvalidArgument)
		}
		p.WindowDays |= 1 << d
	}
	start, err := parseClock(w.Start)
	if err != nil {
		return p, err
	}
	end, err := parseClock(w.End)
	if err != nil {
		return p, err
	}
	p.WindowStart, p.WindowEnd = int64(start), int64(end)
	return p, nil
}

// CheckWindow validates a window before anything is stored.
func CheckWindow(w *Window) error {
	_, err := windowParams("", w)
	return err
}

// SetWindow sets or (nil) clears the change window of a stack.
func (s *Service) SetWindow(ctx context.Context, name string, w *Window) error {
	p, err := windowParams(name, w)
	if err != nil {
		return err
	}
	n, err := s.Store.SetGitStackWindow(ctx, p)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: Git stack %q not found", errdefs.ErrNotFound, name)
	}
	return nil
}

// WindowOf returns the change window of a stored stack, nil without one.
func WindowOf(r db.GitStack) *Window { return stacks.GitInfoFrom(r).Window }

// InWindow reports whether automatic deploys of a stack are allowed at t (in t's location).
func InWindow(r db.GitStack, t time.Time) bool {
	if r.WindowDays == 0 {
		return true
	}
	day := func(d time.Weekday) bool { return r.WindowDays&(1<<int(d)) != 0 }
	m := int64(t.Hour()*60 + t.Minute())
	start, end := r.WindowStart, r.WindowEnd
	switch {
	case start == end:
		return day(t.Weekday())
	case start < end:
		return day(t.Weekday()) && m >= start && m < end
	default:
		// Past midnight: the evening of an allowed day, or the morning after one.
		yesterday := t.AddDate(0, 0, -1).Weekday()
		return day(t.Weekday()) && m >= start || day(yesterday) && m < end
	}
}

// waitingDays lists the weekdays of a window, for messages.
func waitingDays(w *Window) string {
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	var out []string
	for _, d := range w.Days {
		out = append(out, names[d])
	}
	return fmt.Sprintf("%s %s–%s", strings.Join(out, ","), w.Start, w.End)
}

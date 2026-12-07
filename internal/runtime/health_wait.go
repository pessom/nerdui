// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"fmt"
	"io"
	"time"
)

// healthPoll is how often WaitHealthy looks at the container.
var healthPoll = 2 * time.Second

// WaitHealthy checks a new container for up to d (#55): with a healthcheck it must become
// healthy, without one it must keep running the whole time. It fails when the container exits
// or turns unhealthy. Use it as RecreateOptions.Verify.
func WaitHealthy(c Containers, namespace string, d time.Duration) func(ctx context.Context, id string, out io.Writer) error {
	return func(ctx context.Context, id string, out io.Writer) error {
		_, _ = fmt.Fprintf(out, "\x1b[1mWatching the new container for %s\x1b[0m\r\n", d)
		deadline := time.Now().Add(d)
		for {
			list, err := c.List(ctx, namespace)
			if err != nil {
				return fmt.Errorf("watch the new container: %w", err)
			}
			var ct *Container
			for i := range list {
				if list[i].ID == id {
					ct = &list[i]
				}
			}
			switch {
			case ct == nil:
				return fmt.Errorf("the new container is gone")
			case ct.State != StateRunning:
				return fmt.Errorf("the new container is %s", ct.State)
			case ct.Health == "unhealthy":
				return fmt.Errorf("the new container is unhealthy")
			case ct.Health == "healthy":
				_, _ = fmt.Fprintf(out, "The new container is healthy\r\n")
				return nil
			}
			if !time.Now().Before(deadline) {
				if ct.Health != "" {
					return fmt.Errorf("the new container did not become healthy within %s", d)
				}
				_, _ = fmt.Fprintf(out, "The new container kept running for %s\r\n", d)
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(healthPoll):
			}
		}
	}
}

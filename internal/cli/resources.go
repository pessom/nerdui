// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func pathEscape(s string) string { return url.PathEscape(s) }

func age(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Environment is an environment of the server.
type Environment struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Kind             string   `json:"kind"`
	DefaultNamespace string   `json:"defaultNamespace"`
	Tags             []string `json:"tags"`
}

func (a *App) envCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "env", Aliases: []string{"environments"}, Short: "Environments (hosts) of the server"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List environments",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			var out struct {
				Environments []Environment `json:"environments"`
			}
			if err := cl.Do(cmd.Context(), "GET", "api/v1/environments", nil, nil, &out); err != nil {
				return err
			}
			rows := make([][]string, 0, len(out.Environments))
			for _, e := range out.Environments {
				rows = append(rows, []string{e.ID, e.Name, e.Kind, strings.Join(e.Tags, ",")})
			}
			return a.print(out.Environments, []string{"ID", "NAME", "KIND", "TAGS"}, rows)
		},
	})
	return cmd
}

// Container is a container as the API lists it.
type Container struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Image     string    `json:"image"`
	State     string    `json:"state"`
	Health    string    `json:"health,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	Ports     []struct {
		HostIP        string `json:"hostIp"`
		HostPort      int    `json:"hostPort"`
		ContainerPort int    `json:"containerPort"`
		Protocol      string `json:"protocol"`
	} `json:"ports"`
}

func (a *App) listContainers(ctx context.Context) ([]Container, error) {
	cl, err := a.api()
	if err != nil {
		return nil, err
	}
	var out struct {
		Containers []Container `json:"containers"`
	}
	err = cl.Do(ctx, "GET", a.envPath("containers"), a.nsQuery(), nil, &out)
	return out.Containers, err
}

// resolveContainer finds a container by its name, ID or ID prefix, as nerdctl does.
func (a *App) resolveContainer(ctx context.Context, ref string) (Container, error) {
	cs, err := a.listContainers(ctx)
	if err != nil {
		return Container{}, err
	}
	var found []Container
	for _, c := range cs {
		if c.ID == ref || c.Name == ref {
			return c, nil
		}
		if strings.HasPrefix(c.ID, ref) {
			found = append(found, c)
		}
	}
	switch len(found) {
	case 0:
		return Container{}, fmt.Errorf("no container %q in environment %s", ref, a.environment())
	case 1:
		return found[0], nil
	default:
		return Container{}, fmt.Errorf("%q matches %d containers: use more of the ID", ref, len(found))
	}
}

func (a *App) containerPath(c Container, rest ...string) string {
	return a.envPath(append([]string{"containers", pathEscape(c.ID)}, rest...)...)
}

func (a *App) nsOf(c Container) url.Values {
	return url.Values{"namespace": {c.Namespace}}
}

func (a *App) psCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "ps",
		Short: "List containers (running ones; -a for all)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cs, err := a.listContainers(cmd.Context())
			if err != nil {
				return err
			}
			shown := cs[:0]
			for _, c := range cs {
				if all || c.State == "running" || c.State == "paused" || c.State == "restarting" {
					shown = append(shown, c)
				}
			}
			rows := make([][]string, 0, len(shown))
			for _, c := range shown {
				state := c.State
				if c.Health != "" {
					state += " (" + c.Health + ")"
				}
				var ports []string
				for _, p := range c.Ports {
					if p.HostPort != 0 {
						ports = append(ports, fmt.Sprintf("%d->%d/%s", p.HostPort, p.ContainerPort, p.Protocol))
					}
				}
				rows = append(rows, []string{shortID(c.ID), c.Name, c.Image, state, age(c.CreatedAt), strings.Join(ports, ",")})
			}
			return a.print(shown, []string{"ID", "NAME", "IMAGE", "STATE", "CREATED", "PORTS"}, rows)
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "show stopped containers too")
	return cmd
}

func (a *App) containersCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "container", Aliases: []string{"containers"}, Short: "Manage containers"}
	ls := a.psCmd()
	ls.Use, ls.Aliases = "list", []string{"ls", "ps"}
	cmd.AddCommand(ls)
	for _, action := range []string{"start", "stop", "restart", "kill", "pause", "unpause"} {
		cmd.AddCommand(&cobra.Command{
			Use:   action + " <container>...",
			Short: strings.ToUpper(action[:1]) + action[1:] + " containers",
			Args:  cobra.MinimumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				cl, err := a.api()
				if err != nil {
					return err
				}
				for _, ref := range args {
					c, err := a.resolveContainer(cmd.Context(), ref)
					if err != nil {
						return err
					}
					if err := cl.Do(cmd.Context(), "POST", a.containerPath(c, action), a.nsOf(c), nil, nil); err != nil {
						return fmt.Errorf("%s: %w", ref, err)
					}
					fmt.Fprintln(a.Out, c.Name)
				}
				return nil
			},
		})
	}
	var force, volumes bool
	rm := &cobra.Command{
		Use:     "rm <container>...",
		Aliases: []string{"remove"},
		Short:   "Remove containers",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			for _, ref := range args {
				c, err := a.resolveContainer(cmd.Context(), ref)
				if err != nil {
					return err
				}
				q := a.nsOf(c)
				q.Set("force", fmt.Sprint(force))
				q.Set("volumes", fmt.Sprint(volumes))
				if err := cl.Do(cmd.Context(), "DELETE", a.containerPath(c), q, nil, nil); err != nil {
					return fmt.Errorf("%s: %w", ref, err)
				}
				fmt.Fprintln(a.Out, c.Name)
			}
			return nil
		},
	}
	rm.Flags().BoolVarP(&force, "force", "f", false, "remove running containers too")
	rm.Flags().BoolVarP(&volumes, "volumes", "v", false, "remove their anonymous volumes")
	inspect := &cobra.Command{
		Use:   "inspect <container>",
		Short: "Show the container's inspect JSON",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			c, err := a.resolveContainer(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			resp, err := cl.Raw(cmd.Context(), "GET", a.containerPath(c, "inspect"), a.nsOf(c), nil)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			var v any
			if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
				return err
			}
			enc := json.NewEncoder(a.Out)
			enc.SetIndent("", "  ")
			return enc.Encode(v)
		},
	}
	cmd.AddCommand(rm, inspect, a.logsCmd(), a.execCmd())
	return cmd
}

// LogLine is a line of a container's log stream.
type LogLine struct {
	Stream string `json:"stream"`
	TS     string `json:"ts"`
	Line   string `json:"line"`
}

func (a *App) logsCmd() *cobra.Command {
	var follow, timestamps bool
	var tail, since string
	cmd := &cobra.Command{
		Use:   "logs <container>",
		Short: "Show a container's logs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, err := a.api()
			if err != nil {
				return err
			}
			c, err := a.resolveContainer(ctx, args[0])
			if err != nil {
				return err
			}
			q := a.nsOf(c)
			if tail != "" {
				q.Set("tail", tail)
			}
			if since != "" {
				q.Set("since", since)
			}
			if !follow {
				q.Set("timestamps", fmt.Sprint(timestamps))
				resp, err := cl.Raw(ctx, "GET", a.containerPath(c, "logs"), q, nil)
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				_, err = io.Copy(a.Out, resp.Body)
				return err
			}
			q.Set("follow", "true")
			conn, err := cl.Dial(ctx, a.containerPath(c, "logs", "stream"), q)
			if err != nil {
				return err
			}
			defer func() { _ = conn.CloseNow() }()
			return readStream(ctx, conn, func(data json.RawMessage) error {
				var lines []LogLine
				if err := json.Unmarshal(data, &lines); err != nil {
					return err
				}
				for _, l := range lines {
					w := a.Out
					if l.Stream == "stderr" {
						w = a.Err
					}
					if timestamps && l.TS != "" {
						fmt.Fprint(w, l.TS, " ")
					}
					fmt.Fprintln(w, l.Line)
				}
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&follow, "follow", "f", false, "keep printing new lines")
	f.BoolVarP(&timestamps, "timestamps", "t", false, "prefix lines with their time")
	f.StringVar(&tail, "tail", "", `only the last N lines ("all": every line)`)
	f.StringVar(&since, "since", "", "lines since a time (RFC 3339) or a duration (10m)")
	return cmd
}

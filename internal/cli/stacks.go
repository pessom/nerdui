// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// Stack is a compose project as the API lists it.
type Stack struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Mode       string `json:"mode"`
	Status     string `json:"status"`
	Containers int    `json:"containers"`
	Running    int    `json:"running"`
	Error      string `json:"error,omitempty"`
}

type jobAnswer struct {
	Job Job `json:"job"`
}

func (a *App) stackPath(name string, rest ...string) string {
	return a.envPath(append([]string{"stacks", pathEscape(name)}, rest...)...)
}

func (a *App) stacksCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "stack", Aliases: []string{"stacks"}, Short: "Manage stacks (compose projects)"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List stacks",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			var out struct {
				Stacks []Stack `json:"stacks"`
			}
			if err := cl.Do(cmd.Context(), "GET", a.envPath("stacks"), a.nsQuery(), nil, &out); err != nil {
				return err
			}
			rows := make([][]string, 0, len(out.Stacks))
			for _, s := range out.Stacks {
				rows = append(rows, []string{s.Name, s.Status, fmt.Sprintf("%d/%d", s.Running, s.Containers), s.Mode})
			}
			return a.print(out.Stacks, []string{"NAME", "STATUS", "RUNNING", "MODE"}, rows)
		},
	})

	for _, op := range []string{"up", "down", "start", "stop", "restart", "pull"} {
		var detach, pull, removeOrphans, volumes bool
		c := &cobra.Command{
			Use:   op + " <stack>",
			Short: "Run nerdctl compose " + op + " for a stack and show its output",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				body := map[string]any{}
				if pull {
					body["pull"] = true
				}
				if removeOrphans {
					body["removeOrphans"] = true
				}
				if volumes {
					body["volumes"], body["confirm"] = true, args[0]
				}
				return a.stackOp(cmd.Context(), args[0], op, body, detach)
			},
		}
		c.Flags().BoolVarP(&detach, "detach", "d", false, "print the job's ID instead of waiting for it")
		switch op {
		case "up":
			c.Flags().BoolVar(&pull, "pull", false, "pull images first and recreate containers whose image changed")
			c.Flags().BoolVar(&removeOrphans, "remove-orphans", false, "remove containers of services no longer defined")
		case "down":
			c.Flags().BoolVar(&removeOrphans, "remove-orphans", false, "remove containers of services no longer defined")
			c.Flags().BoolVarP(&volumes, "volumes", "v", false, "remove the stack's volumes (their data is lost)")
		}
		cmd.AddCommand(c)
	}

	var file, envFile string
	var detach, pull, noUp bool
	deploy := &cobra.Command{
		Use:   "deploy <stack> -f <compose file>",
		Short: "Create or update a stack from a compose file and bring it up",
		Long: `Create the stack, or replace its compose file (and .env with --env-file), then run
"compose up" and show its output. "-f -" reads the compose file from standard input.`,
		Example: `  nerduictl stack deploy web -f compose.yaml --pull
  nerduictl -e edge stack deploy web -f compose.yaml --env-file .env`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			compose, err := a.readFile(file)
			if err != nil {
				return err
			}
			var envContent *string
			if envFile != "" {
				b, err := a.readFile(envFile)
				if err != nil {
					return err
				}
				envContent = &b
			}
			created, err := a.writeStack(ctx, args[0], compose, envContent)
			if err != nil {
				return err
			}
			if created {
				fmt.Fprintf(a.Err, "Stack %s created.\n", args[0])
			} else {
				fmt.Fprintf(a.Err, "Stack %s updated.\n", args[0])
			}
			if noUp {
				return nil
			}
			body := map[string]any{}
			if pull {
				body["pull"] = true
			}
			return a.stackOp(ctx, args[0], "up", body, detach)
		},
	}
	f := deploy.Flags()
	f.StringVarP(&file, "file", "f", "", `compose file ("-": standard input)`)
	f.StringVar(&envFile, "env-file", "", "file to store as the stack's .env")
	f.BoolVar(&pull, "pull", false, "pull images first and recreate containers whose image changed")
	f.BoolVar(&noUp, "no-up", false, "only store the files, do not run compose up")
	f.BoolVarP(&detach, "detach", "d", false, "print the job's ID instead of waiting for it")
	_ = deploy.MarkFlagRequired("file")
	cmd.AddCommand(deploy)
	return cmd
}

func (a *App) readFile(name string) (string, error) {
	var b []byte
	var err error
	if name == "-" {
		b, err = io.ReadAll(io.LimitReader(a.In, 1<<20))
	} else {
		b, err = os.ReadFile(name) //nolint:gosec // G304: a file the user named
	}
	return string(b), err
}

func (a *App) stackOp(ctx context.Context, name, op string, body map[string]any, detach bool) error {
	cl, err := a.api()
	if err != nil {
		return err
	}
	var out jobAnswer
	if err := cl.Do(ctx, "POST", a.stackPath(name, op), a.nsQuery(), body, &out); err != nil {
		return err
	}
	return a.startedJob(ctx, out.Job, detach)
}

// writeStack creates a stack or replaces its files; it reports whether it created it.
func (a *App) writeStack(ctx context.Context, name, compose string, env *string) (bool, error) {
	cl, err := a.api()
	if err != nil {
		return false, err
	}
	var cur struct {
		Version string `json:"version"`
	}
	err = cl.Do(ctx, "GET", a.stackPath(name, "files", "compose"), nil, nil, &cur)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		body := map[string]any{"name": name, "compose": compose}
		if env != nil {
			body["env"] = *env
		}
		return true, cl.Do(ctx, "POST", a.envPath("stacks"), a.nsQuery(), body, nil)
	}
	if err != nil {
		return false, err
	}
	put := func(kind, content, version string) error {
		return cl.Do(ctx, "PUT", a.stackPath(name, "files", kind), nil,
			map[string]string{"content": content, "version": version}, nil)
	}
	if err := put("compose", compose, cur.Version); err != nil {
		return false, fmt.Errorf("compose file: %w", err)
	}
	if env != nil {
		var curEnv struct {
			Version string `json:"version"`
		}
		if err := cl.Do(ctx, "GET", a.stackPath(name, "files", "env"), nil, nil, &curEnv); err != nil {
			return false, err
		}
		if err := put("env", *env, curEnv.Version); err != nil {
			return false, fmt.Errorf(".env: %w", err)
		}
	}
	return false, nil
}

// Image is an image as the API lists it.
type Image struct {
	Name       string `json:"name"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Digest     string `json:"digest"`
	CreatedAt  string `json:"createdAt"`
	Size       int64  `json:"size"`
	Containers int    `json:"containers"`
}

func humanSize(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

func (a *App) imagesCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "image", Aliases: []string{"images"}, Short: "Manage images"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List images",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			var out struct {
				Images []Image `json:"images"`
			}
			if err := cl.Do(cmd.Context(), "GET", a.envPath("images"), a.nsQuery(), nil, &out); err != nil {
				return err
			}
			rows := make([][]string, 0, len(out.Images))
			for _, i := range out.Images {
				digest := strings.TrimPrefix(i.Digest, "sha256:")
				rows = append(rows, []string{i.Repository, i.Tag, shortID(digest), humanSize(i.Size), fmt.Sprint(i.Containers)})
			}
			return a.print(out.Images, []string{"REPOSITORY", "TAG", "DIGEST", "SIZE", "CONTAINERS"}, rows)
		},
	})
	var platform string
	var detach bool
	pull := &cobra.Command{
		Use:   "pull <reference>",
		Short: "Pull an image and show the progress",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			body := map[string]any{"reference": args[0]}
			if platform != "" {
				body["platform"] = platform
			}
			var out jobAnswer
			if err := cl.Do(cmd.Context(), "POST", a.envPath("images", "pull"), a.nsQuery(), body, &out); err != nil {
				return err
			}
			return a.startedJob(cmd.Context(), out.Job, detach)
		},
	}
	pull.Flags().StringVar(&platform, "platform", "", "platform, e.g. linux/arm64 (default: the host's)")
	pull.Flags().BoolVarP(&detach, "detach", "d", false, "print the job's ID instead of waiting for it")
	cmd.AddCommand(pull)
	return cmd
}

func (a *App) jobsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "job", Aliases: []string{"jobs"}, Short: "Background jobs (deploys, pulls, builds)"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List recent jobs",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			var out struct {
				Jobs []Job `json:"jobs"`
			}
			if err := cl.Do(cmd.Context(), "GET", "api/v1/jobs", nil, nil, &out); err != nil {
				return err
			}
			rows := make([][]string, 0, len(out.Jobs))
			for _, j := range out.Jobs {
				rows = append(rows, []string{j.ID, j.Status, j.Environment, j.Title, j.User})
			}
			return a.print(out.Jobs, []string{"ID", "STATUS", "ENVIRONMENT", "TITLE", "USER"}, rows)
		},
	}, &cobra.Command{
		Use:   "watch <job>",
		Short: "Show a job's output until it ends; fails when the job fails",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.watchJob(cmd.Context(), args[0])
		},
	}, &cobra.Command{
		Use:   "cancel <job>",
		Short: "Cancel a running job",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			return cl.Do(cmd.Context(), "POST", "api/v1/jobs/"+pathEscape(args[0])+"/cancel", nil, nil, nil)
		},
	})
	return cmd
}

func (a *App) apiCmd() *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "api <method> <path>",
		Short: "Call any API endpoint and print the answer",
		Long: `Call an endpoint of the API (see API documentation in nerdui) with the context's key and print
the answer. The path is relative to /api/v1 unless it starts with /api/.`,
		Example: `  nerduictl api GET /environments
  nerduictl api POST /environments/local/images/pull -d '{"reference":"nginx:1.27"}'
  nerduictl api GET '/environments/local/containers?namespace=*'`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cl, err := a.api()
			if err != nil {
				return err
			}
			p := args[1]
			if !strings.HasPrefix(p, "/api/") {
				p = "/api/v1/" + strings.TrimPrefix(p, "/")
			}
			u, err := url.Parse(p)
			if err != nil {
				return err
			}
			var body any
			if data != "" {
				if data == "-" || strings.HasPrefix(data, "@") {
					s, err := a.readFile(strings.TrimPrefix(data, "@"))
					if err != nil {
						return err
					}
					data = s
				}
				body = []byte(data)
			}
			resp, err := cl.Raw(cmd.Context(), strings.ToUpper(args[0]), u.Path, u.Query(), body)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			_, err = io.Copy(a.Out, resp.Body)
			return err
		},
	}
	cmd.Flags().StringVarP(&data, "data", "d", "", `JSON body ("@file" or "-" to read it)`)
	return cmd
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/pessom/nerdui/internal/version"
)

// App holds what the commands share: streams, flags, the configuration and the client.
type App struct {
	In       io.Reader
	Out, Err io.Writer

	contextName string
	server      string
	env         string
	namespace   string
	output      string
	insecure    bool

	cfg    *Config
	client *Client
	ctx    *Context
}

// exitError ends the program with a code without printing anything more (a job or a
// command in a container failed and said why).
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// Main runs nerduictl with the process's streams and returns its exit code.
func Main(ctx context.Context, args []string) int {
	return Run(ctx, args, os.Stdin, os.Stdout, os.Stderr)
}

// Run runs nerduictl with the given streams and returns its exit code.
func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	a := &App{In: in, Out: out, Err: errOut}
	root := a.Root()
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	var ee exitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.code
	default:
		fmt.Fprintln(a.Err, "Error:", err)
		return 1
	}
}

// Root is the nerduictl command.
func (a *App) Root() *cobra.Command {
	root := &cobra.Command{
		Use:   "nerduictl",
		Short: "Command-line client of nerdui",
		Long: `nerduictl manages containers, stacks, images and jobs of a nerdui server through its API.

Sign in once with "nerduictl login https://nerdui.example.com"; commands then use the current
context. NERDUI_SERVER and NERDUI_TOKEN (an API key) override it, e.g. in CI.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	f := root.PersistentFlags()
	f.StringVar(&a.contextName, "context", "", "context to use instead of the current one")
	f.StringVar(&a.server, "server", "", "server URL (overrides the context; $NERDUI_SERVER)")
	f.StringVarP(&a.env, "env", "e", "", "environment (default: the context's, else local)")
	f.StringVarP(&a.namespace, "namespace", "n", "", "containerd namespace (default: the environment's)")
	f.StringVarP(&a.output, "output", "o", "table", "output format: table or json")
	f.BoolVar(&a.insecure, "insecure", false, "skip TLS certificate verification")
	root.AddCommand(
		a.loginCmd(), a.logoutCmd(), a.contextCmd(), a.versionCmd(), a.apiCmd(),
		a.envCmd(), a.containersCmd(), a.psCmd(), a.logsCmd(), a.execCmd(),
		a.stacksCmd(), a.imagesCmd(), a.jobsCmd(), a.proceduresCmd(),
	)
	return root
}

func (a *App) config() (*Config, error) {
	if a.cfg == nil {
		cfg, err := loadConfig()
		if err != nil {
			return nil, err
		}
		a.cfg = cfg
	}
	return a.cfg, nil
}

// current is the context of this run: --context, else the current one, with the flags and
// environment variables applied.
func (a *App) current() (*Context, error) {
	if a.ctx != nil {
		return a.ctx, nil
	}
	cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	name := a.contextName
	if name == "" {
		name = cfg.Current
	}
	c := &Context{}
	if saved, ok := cfg.Contexts[name]; ok {
		*c = *saved
	} else if a.contextName != "" {
		return nil, fmt.Errorf("no context %q", a.contextName)
	}
	if v := os.Getenv("NERDUI_SERVER"); v != "" {
		c.Server = v
	}
	if v := os.Getenv("NERDUI_TOKEN"); v != "" {
		c.Token = v
	}
	if a.server != "" {
		c.Server = a.server
	}
	if a.insecure {
		c.Insecure = true
	}
	if c.Server == "" || c.Token == "" {
		return nil, errors.New("not signed in: run nerduictl login <server>, or set NERDUI_SERVER and NERDUI_TOKEN")
	}
	a.ctx = c
	return c, nil
}

func userAgent() string {
	return fmt.Sprintf("nerduictl/%s (%s/%s)", version.Get().Version, runtime.GOOS, runtime.GOARCH)
}

// api is the client of the current context.
func (a *App) api() (*Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	c, err := a.current()
	if err != nil {
		return nil, err
	}
	cl, err := NewClient(c.Server, c.Token, c.Insecure, c.CACert)
	if err != nil {
		return nil, err
	}
	cl.UserAgent = userAgent()
	a.client = cl
	return cl, nil
}

// environment is --env, else the context's, else local.
func (a *App) environment() string {
	if a.env != "" {
		return a.env
	}
	if c, err := a.current(); err == nil && c.Environment != "" {
		return c.Environment
	}
	return "local"
}

func (a *App) nsQuery() map[string][]string {
	ns := a.namespace
	if ns == "" {
		if c, err := a.current(); err == nil {
			ns = c.Namespace
		}
	}
	if ns == "" {
		return nil
	}
	return map[string][]string{"namespace": {ns}}
}

// envPath is the API path of the environment: "api/v1/environments/<env>/<rest>".
func (a *App) envPath(rest ...string) string {
	return "api/v1/environments/" + pathEscape(a.environment()) + "/" + strings.Join(rest, "/")
}

// print writes v as JSON with -o json, else a table of the rows.
func (a *App) print(v any, header []string, rows [][]string) error {
	switch a.output {
	case "json":
		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	case "table", "":
		tw := tabwriter.NewWriter(a.Out, 0, 0, 3, ' ', 0)
		fmt.Fprintln(tw, strings.Join(header, "\t"))
		for _, r := range rows {
			fmt.Fprintln(tw, strings.Join(r, "\t"))
		}
		return tw.Flush()
	default:
		return fmt.Errorf("unknown output format %q: want table or json", a.output)
	}
}

func (a *App) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the client's and the server's versions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v := version.Get()
			fmt.Fprintf(a.Out, "Client: nerduictl %s (commit %s, %s %s)\n", v.Version, v.Commit, v.GoVersion, v.Platform)
			cl, err := a.api()
			if err != nil {
				return nil //nolint:nilerr // the client's version is still useful
			}
			var srv struct {
				Nerdui struct {
					Version string `json:"version"`
				} `json:"nerdui"`
			}
			if err := cl.Do(cmd.Context(), "GET", "api/v1/version", nil, nil, &srv); err != nil {
				return err
			}
			fmt.Fprintln(a.Out, "Server: nerdui", srv.Nerdui.Version)
			return nil
		},
	}
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func (a *App) loginCmd() *cobra.Command {
	var name, token, caCert, environment string
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login <server>",
		Short: "Sign in to a server and save it as a context",
		Long: `Sign in to a nerdui server. Without --token, nerduictl shows a code and opens nerdui in a
browser, where you approve the sign-in and choose the access of its API key. With --token
(or "-" to read it from standard input) it uses an API key created under API keys.`,
		Example: `  nerduictl login https://nerdui.example.com
  nerduictl login https://10.0.0.5:9443 --insecure --name lab
  echo "$KEY" | nerduictl login https://nerdui.example.com --token -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			server := args[0]
			if !strings.Contains(server, "://") {
				server = "https://" + server
			}
			cl, err := NewClient(server, "", a.insecure, caCert)
			if err != nil {
				return err
			}
			cl.UserAgent = userAgent()
			ctx := cmd.Context()
			if token == "-" {
				line, err := bufio.NewReader(a.In).ReadString('\n')
				if err != nil && line == "" {
					return fmt.Errorf("read the key: %w", err)
				}
				token = strings.TrimSpace(line)
			}
			if token == "" {
				if token, err = a.deviceLogin(ctx, cl, !noBrowser); err != nil {
					return err
				}
			}
			cl.token = token
			var me struct {
				User struct {
					Username string `json:"username"`
				} `json:"user"`
			}
			if err := cl.Do(ctx, "GET", "api/v1/auth/me", nil, nil, &me); err != nil {
				return fmt.Errorf("check the key: %w", err)
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			if name == "" {
				u, _ := url.Parse(server)
				name = u.Hostname()
			}
			if cfg.Contexts == nil {
				cfg.Contexts = map[string]*Context{}
			}
			cfg.Contexts[name] = &Context{
				Server: server, Token: token, Environment: environment, Insecure: a.insecure, CACert: caCert,
			}
			cfg.Current = name
			if err := cfg.save(); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "Signed in to %s as %s; context %q is current.\n", server, me.User.Username, name)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "context name (default: the server's host name)")
	f.StringVar(&token, "token", "", `API key to use instead of signing in in a browser ("-": read from stdin)`)
	f.StringVar(&caCert, "ca-cert", "", "PEM file of the CA that signed the server's certificate")
	f.StringVar(&environment, "default-env", "", "default environment of the context")
	f.BoolVar(&noBrowser, "no-browser", false, "only print the sign-in address, do not open a browser")
	return cmd
}

// deviceLogin gets an API key through the server's device sign-in (#88).
func (a *App) deviceLogin(ctx context.Context, cl *Client, browser bool) (string, error) {
	host, _ := os.Hostname()
	var codes struct {
		DeviceCode       string `json:"deviceCode"`
		UserCode         string `json:"userCode"`
		VerificationPath string `json:"verificationPath"`
		ExpiresIn        int    `json:"expiresIn"`
		Interval         int    `json:"interval"`
	}
	if err := cl.Do(ctx, "POST", "api/v1/auth/device", nil,
		map[string]string{"client": "nerduictl", "host": host}, &codes); err != nil {
		return "", err
	}
	link := cl.URL(codes.VerificationPath, nil)
	if !cl.sameServer(link) {
		return "", fmt.Errorf("the server answered a sign-in page elsewhere (%s)", link)
	}
	fmt.Fprintf(a.Err, "Approve the sign-in in nerdui with the code %s:\n  %s\n", codes.UserCode, link)
	if browser && openBrowser(ctx, link) == nil {
		fmt.Fprintln(a.Err, "(opened in your browser)")
	}
	interval := time.Duration(max(codes.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(codes.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		pollWait(interval)
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var out struct {
			Key string `json:"key"`
		}
		err := cl.Do(ctx, "POST", "api/v1/auth/device/token", nil, map[string]string{"deviceCode": codes.DeviceCode}, &out)
		var apiErr *APIError
		switch {
		case err == nil:
			return out.Key, nil
		case errors.As(err, &apiErr) && apiErr.Code == "authorization_pending":
		case errors.As(err, &apiErr) && apiErr.Code == "slow_down":
			interval += 5 * time.Second
		case errors.As(err, &apiErr) && apiErr.Code == "access_denied":
			return "", errors.New("the sign-in was refused")
		default:
			return "", err
		}
	}
	return "", errors.New("the code expired; run nerduictl login again")
}

// openBrowser opens a link of the server (checked by the caller) in the user's browser.
func openBrowser(ctx context.Context, link string) error {
	// The opener outlives the sign-in: do not kill it when the command ends.
	ctx = context.WithoutCancel(ctx)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", link) //nolint:gosec // G204: an http(s) link of the server
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", link) //nolint:gosec // G204: as above
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display")
		}
		cmd = exec.CommandContext(ctx, "xdg-open", link) //nolint:gosec // G204: as above
	}
	return cmd.Start()
}

func (a *App) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout [context]",
		Short: "Forget a context and its API key (the current one by default)",
		Long: `Forget a context. The API key stays valid on the server until you revoke it under API keys
in nerdui.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			name := cfg.Current
			if len(args) == 1 {
				name = args[0]
			}
			if _, ok := cfg.Contexts[name]; !ok {
				return fmt.Errorf("no context %q", name)
			}
			delete(cfg.Contexts, name)
			if cfg.Current == name {
				cfg.Current = ""
			}
			if err := cfg.save(); err != nil {
				return err
			}
			fmt.Fprintf(a.Out, "Context %q removed; revoke its API key in nerdui if it is no longer needed.\n", name)
			return nil
		},
	}
}

func (a *App) contextCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "context", Short: "List and switch contexts (servers)"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List contexts",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			type row struct {
				Name, Server, Environment string
				Current                   bool
			}
			var out []row
			var rows [][]string
			for _, n := range cfg.names() {
				c := cfg.Contexts[n]
				cur := ""
				if n == cfg.Current {
					cur = "*"
				}
				out = append(out, row{n, c.Server, c.Environment, n == cfg.Current})
				rows = append(rows, []string{cur, n, c.Server, c.Environment})
			}
			return a.print(out, []string{"CURRENT", "NAME", "SERVER", "ENVIRONMENT"}, rows)
		},
	}, &cobra.Command{
		Use:   "use <name>",
		Short: "Make a context current",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			if _, ok := cfg.Contexts[args[0]]; !ok {
				return fmt.Errorf("no context %q", args[0])
			}
			cfg.Current = args[0]
			return cfg.save()
		},
	}, &cobra.Command{
		Use:   "set-env <environment>",
		Short: "Set the default environment of the current context",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			c, ok := cfg.Contexts[cfg.Current]
			if !ok {
				return errors.New("no current context")
			}
			c.Environment = args[0]
			return cfg.save()
		},
	})
	return cmd
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/pessom/nerdui/internal/agent"
	"github.com/pessom/nerdui/internal/config"
	"github.com/pessom/nerdui/internal/version"
)

// newAgentCmd runs nerdui as an agent of a remote host (#69, #70, ADR-0062).
func newAgentCmd(stderr io.Writer) *cobra.Command {
	cfg := config.Default()
	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Connect this host to a nerdui server as a remote environment",
		Long: "Runs nerdui as an agent: it connects to the nerdui server it was enrolled with and\n" +
			"serves this host's containers, stacks, images, volumes and networks through that\n" +
			"connection. It opens no port and has no web UI of its own.\n\n" +
			"Enrol it first with the command shown on the server's Environments page:\n" +
			"  nerdui agent join https://server:9443 --token … --fingerprint …",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cfg.Validate(); err != nil {
				return fmt.Errorf("invalid configuration:\n%w", err)
			}
			state, err := agent.LoadState(cfg.DataDir)
			if err != nil {
				return err
			}
			return serveNerdui(cmd.Context(), cfg, stderr, &state)
		},
	}
	config.BindServeFlags(cmd.Flags(), &cfg)
	cmd.AddCommand(newAgentJoinCmd())
	return cmd
}

func newAgentJoinCmd() *cobra.Command {
	cfg := config.Default()
	var token, fingerprint string
	cmd := &cobra.Command{
		Use:   "join <server-url>",
		Short: "Enrol this host with a nerdui server",
		Long: "Enrols this host with the server using the one-time token from the server's\n" +
			"Environments page, then stores the agent's key in the data directory. Start the agent\n" +
			"afterwards with `nerdui agent` (or the systemd unit with NERDUI_ARGS=agent).",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if token == "" {
				return fmt.Errorf("--token is required")
			}
			if _, err := cfg.EnsureDataDir(); err != nil {
				return err
			}
			s, err := agent.Join(cmd.Context(), agent.JoinOptions{
				Server: args[0], Token: token, Fingerprint: fingerprint, DataDir: cfg.DataDir, Version: version.Version,
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(),
				"Enrolled as environment %q (%s) on %s.\nStart the agent: nerdui agent\n", s.Environment, s.Name, s.Server)
			return err
		},
	}
	config.BindDataDirFlag(cmd.Flags(), &cfg)
	cmd.Flags().StringVar(&token, "token", "", "one-time enrolment token from the server")
	cmd.Flags().StringVar(&fingerprint, "fingerprint", "",
		"SHA-256 fingerprint of the server's self-signed certificate (omit for a certificate signed by a CA)")
	return cmd
}

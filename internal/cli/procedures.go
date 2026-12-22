// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

// Procedure is a procedure as the API lists it (#83).
type Procedure struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Owner       string `json:"owner"`
	LastRunAt   string `json:"lastRunAt,omitempty"`
	LastStatus  string `json:"lastStatus,omitempty"`
	Stages      []any  `json:"stages"`
}

func (a *App) listProcedures(ctx context.Context) ([]Procedure, error) {
	cl, err := a.api()
	if err != nil {
		return nil, err
	}
	var out struct {
		Procedures []Procedure `json:"procedures"`
	}
	err = cl.Do(ctx, "GET", "api/v1/procedures", nil, nil, &out)
	return out.Procedures, err
}

func (a *App) proceduresCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "procedure", Aliases: []string{"procedures"}, Short: "Run procedures (chains of operations)"}
	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List procedures",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ps, err := a.listProcedures(cmd.Context())
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(ps))
			for _, p := range ps {
				rows = append(rows, []string{strconv.FormatInt(p.ID, 10), p.Name, fmt.Sprint(len(p.Stages)), p.Owner, p.LastStatus})
			}
			return a.print(ps, []string{"ID", "NAME", "STAGES", "OWNER", "LAST RUN"}, rows)
		},
	})
	var detach bool
	run := &cobra.Command{
		Use:   "run <procedure>",
		Short: "Run a procedure by name or ID as you and show its output",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			ps, err := a.listProcedures(ctx)
			if err != nil {
				return err
			}
			id := int64(0)
			for _, p := range ps {
				if p.Name == args[0] || strconv.FormatInt(p.ID, 10) == args[0] {
					id = p.ID
					break
				}
			}
			if id == 0 {
				return fmt.Errorf("no procedure %q", args[0])
			}
			cl, err := a.api()
			if err != nil {
				return err
			}
			var out jobAnswer
			if err := cl.Do(ctx, "POST", fmt.Sprintf("api/v1/procedures/%d/run", id), nil, nil, &out); err != nil {
				return err
			}
			return a.startedJob(ctx, out.Job, detach)
		},
	}
	run.Flags().BoolVarP(&detach, "detach", "d", false, "print the job's ID instead of waiting for it")
	cmd.AddCommand(run)
	return cmd
}

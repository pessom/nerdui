// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func (a *App) execCmd() *cobra.Command {
	var user, workdir string
	cmd := &cobra.Command{
		Use:   "exec <container> [-- command...]",
		Short: "Run a command in a running container with a terminal",
		Long: `Run a command in a running container, like "nerdctl exec -it". Without a command, bash runs
if the container has it, else sh. Needs the containers:exec permission.`,
		Example: `  nerduictl exec web
  nerduictl exec web -- ls -l /etc`,
		Args: cobra.MinimumNArgs(1),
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
			for _, arg := range args[1:] {
				q.Add("cmd", arg)
			}
			if user != "" {
				q.Set("user", user)
			}
			if workdir != "" {
				q.Set("workdir", workdir)
			}
			in, isTTY := a.In.(*os.File)
			isTTY = isTTY && term.IsTerminal(int(in.Fd()))
			if isTTY {
				if w, h, err := term.GetSize(int(in.Fd())); err == nil {
					q.Set("cols", strconv.Itoa(w))
					q.Set("rows", strconv.Itoa(h))
				}
			}
			conn, err := cl.Dial(ctx, a.containerPath(c, "exec"), q)
			if err != nil {
				return err
			}
			defer func() { _ = conn.CloseNow() }()
			if isTTY {
				state, err := term.MakeRaw(int(in.Fd()))
				if err == nil {
					defer func() { _ = term.Restore(int(in.Fd()), state) }()
				}
				stop := watchResize(ctx, in, func(cols, rows int) {
					b, _ := json.Marshal(map[string]any{"type": "resize", "cols": cols, "rows": rows})
					_ = conn.Write(ctx, websocket.MessageText, b)
				})
				defer stop()
			}
			go func() {
				buf := make([]byte, 32<<10)
				for {
					n, err := a.In.Read(buf)
					if n > 0 {
						if conn.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}()
			code, err := a.execOutput(ctx, conn)
			if err != nil {
				return err
			}
			if code != 0 {
				return exitError{code}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&user, "user", "u", "", "user name or UID[:GID]")
	cmd.Flags().StringVarP(&workdir, "workdir", "w", "", "working directory in the container")
	return cmd
}

// execOutput copies the terminal output until the session ends and returns its exit code.
func (a *App) execOutput(ctx context.Context, conn *websocket.Conn) (int, error) {
	code := 0
	for {
		typ, b, err := conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				return code, nil
			}
			return code, err
		}
		if typ == websocket.MessageBinary {
			if _, err := a.Out.Write(b); err != nil {
				return code, err
			}
			continue
		}
		var m streamMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return code, err
		}
		switch m.Type {
		case "end":
			return code, nil
		case "error":
			if m.Error != nil {
				return code, &APIError{Code: m.Error.Code, Message: m.Error.Message}
			}
			return code, errors.New("the terminal failed")
		case "data":
			var exit struct {
				ExitCode int `json:"exitCode"`
			}
			if json.Unmarshal(m.Data, &exit) == nil {
				code = exit.ExitCode
			}
		}
	}
}

// Job is a background job of the server.
type Job struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Title       string            `json:"title"`
	Environment string            `json:"environment"`
	User        string            `json:"user"`
	Status      string            `json:"status"`
	Error       string            `json:"error"`
	StartedAt   string            `json:"startedAt"`
	FinishedAt  string            `json:"finishedAt"`
	Result      map[string]string `json:"result"`
}

var errJobDone = errors.New("job done")

// watchJob prints a job's output until it ends; a job that did not succeed is an error.
func (a *App) watchJob(ctx context.Context, id string) error {
	cl, err := a.api()
	if err != nil {
		return err
	}
	conn, err := cl.Dial(ctx, "api/v1/jobs/"+pathEscape(id)+"/stream", nil)
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()
	var last Job
	err = readStream(ctx, conn, func(data json.RawMessage) error {
		var f struct {
			Job    *Job   `json:"job"`
			Output string `json:"output"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return err
		}
		if f.Job != nil {
			last = *f.Job
		}
		if _, err := fmt.Fprint(a.Err, f.Output); err != nil {
			return err
		}
		if last.Status != "" && last.Status != "running" {
			return errJobDone // older servers may not end the stream of a finished job
		}
		return nil
	})
	if errors.Is(err, errJobDone) {
		err = nil
	}
	if err != nil {
		return err
	}
	switch last.Status {
	case "succeeded":
		return nil
	case "":
		return errors.New("the job stream ended without the job's state")
	default:
		msg := last.Status
		if last.Error != "" {
			msg += ": " + last.Error
		}
		fmt.Fprintf(a.Err, "Job %s %s\n", last.ID, msg)
		return exitError{1}
	}
}

// startedJob handles the answer of an operation that started a job: wait for it unless
// --detach, and print its ID.
func (a *App) startedJob(ctx context.Context, job Job, detach bool) error {
	if detach {
		fmt.Fprintln(a.Out, job.ID)
		return nil
	}
	return a.watchJob(ctx, job.ID)
}

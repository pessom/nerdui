// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/notify"
)

// ReportPath is where an agent sends its reports through the tunnel.
const ReportPath = "/report"

// Report tells the server about an agent's work (ADR-0062): events for the server's
// notification channels, and the results of jobs for its audit log. Requests forwarded by the
// server are audited there; their jobs finish on the agent.
type Report struct {
	Events []notify.Event `json:"events,omitempty"`
	Jobs   []JobResult    `json:"jobs,omitempty"`
}

// JobResult is a finished job of the agent.
type JobResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

const (
	// maxQueued bounds the events and job results kept while the server is unreachable.
	maxQueued = 1000
	// maxReport bounds one report: a batch, and what the server reads.
	maxBatch  = 100
	maxReport = 1 << 20
	// reportRetry is how soon a failed report is sent again.
	reportRetry = 30 * time.Second
	// reportTimeout bounds one report.
	reportTimeout = 30 * time.Second
)

// Outbox queues an agent's reports and sends them while the tunnel is up. It is kept in
// memory: reports queued when the agent stops are lost.
type Outbox struct {
	Logger *slog.Logger

	mu      sync.Mutex
	events  []notify.Event
	jobs    []JobResult
	dropped int
	wake    chan struct{}
	// session is the tunnel while connected: secret references are resolved through it.
	session *yamux.Session
}

func (o *Outbox) log() *slog.Logger {
	if o.Logger != nil {
		return o.Logger
	}
	return slog.Default()
}

// Notify queues an event for the server's notification channels; use as notify.Service.Deliver.
func (o *Outbox) Notify(ev notify.Event) {
	o.mu.Lock()
	o.events = append(o.events, ev)
	if len(o.events) > maxQueued {
		o.events = o.events[1:]
		o.dropped++
	}
	o.mu.Unlock()
	o.signal()
}

// JobFinished queues the result of a job for the server's audit log.
func (o *Outbox) JobFinished(id, status, errMsg string) {
	o.mu.Lock()
	o.jobs = append(o.jobs, JobResult{ID: id, Status: status, Error: errMsg})
	if len(o.jobs) > maxQueued {
		o.jobs = o.jobs[1:]
		o.dropped++
	}
	o.mu.Unlock()
	o.signal()
}

func (o *Outbox) signal() {
	o.mu.Lock()
	if o.wake == nil {
		o.wake = make(chan struct{}, 1)
	}
	w := o.wake
	o.mu.Unlock()
	select {
	case w <- struct{}{}:
	default:
	}
}

// take removes the next batch from the queue.
func (o *Outbox) take() Report {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.dropped > 0 {
		o.log().Warn("server unreachable for long: reports dropped", "count", o.dropped)
		o.dropped = 0
	}
	var r Report
	n := min(len(o.events), maxBatch)
	r.Events, o.events = o.events[:n:n], o.events[n:]
	n = min(len(o.jobs), maxBatch)
	r.Jobs, o.jobs = o.jobs[:n:n], o.jobs[n:]
	return r
}

// putBack returns a batch that could not be sent to the front of the queue.
func (o *Outbox) putBack(r Report) {
	o.mu.Lock()
	o.events = append(r.Events, o.events...)
	o.jobs = append(r.Jobs, o.jobs...)
	o.mu.Unlock()
}

// run sends reports over session until it closes or ctx ends.
func (o *Outbox) run(ctx context.Context, session *yamux.Session) {
	o.mu.Lock()
	o.session = session
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		if o.session == session {
			o.session = nil
		}
		o.mu.Unlock()
	}()
	client := &http.Client{
		Timeout: reportTimeout,
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) { return session.Open() },
		},
	}
	o.signal() // send what was queued while offline
	for {
		o.mu.Lock()
		w := o.wake
		o.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-session.CloseChan():
			return
		case <-w:
		case <-time.After(reportRetry):
		}
		for {
			r := o.take()
			if len(r.Events) == 0 && len(r.Jobs) == 0 {
				break
			}
			if err := send(ctx, client, r); err != nil {
				o.putBack(r)
				o.log().Warn("send report to the server", "error", err, "retry_in", reportRetry)
				break
			}
		}
	}
}

func send(ctx context.Context, client *http.Client, r Report) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://server"+ReportPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("server answered %s", resp.Status)
	}
	return nil
}

// serveReports answers the reports an agent sends through its tunnel until the tunnel closes.
func (h *Hub) serveReports(ctx context.Context, env string, session *yamux.Session) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+ReportPath, func(w http.ResponseWriter, r *http.Request) {
		var rep Report
		if err := json.NewDecoder(io.LimitReader(r.Body, maxReport)).Decode(&rep); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "invalid report")
			return
		}
		if h.Reports != nil {
			// The tunnel names the environment: an agent reports only its own.
			for i := range rep.Events {
				rep.Events[i].Environment = env
			}
			h.Reports(env, rep)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST "+SecretsPath, func(w http.ResponseWriter, r *http.Request) {
		var req SecretsRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, maxReport)).Decode(&req); err != nil || len(req.Refs) == 0 || len(req.Refs) > maxRefs {
			httpjson.WriteError(w, http.StatusBadRequest, httpjson.CodeInvalidArgument, "invalid request")
			return
		}
		if h.ResolveSecrets == nil {
			httpjson.WriteError(w, http.StatusNotImplemented, httpjson.CodeUnavailable, "the server has no secret stores")
			return
		}
		// The tunnel names the environment: an agent gets only what its environment may use.
		values, err := h.ResolveSecrets(r.Context(), env, req.Refs)
		if err != nil {
			httpjson.WriteErr(w, r, h.logger(), err)
			return
		}
		httpjson.Write(w, http.StatusOK, SecretsResponse{Values: values})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		<-session.CloseChan()
		_ = srv.Close()
	}()
	// Serve accepts the streams the agent opens; it ends with the session.
	_ = srv.Serve(session)
}

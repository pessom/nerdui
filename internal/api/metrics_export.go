// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/pessom/nerdui/internal/environment"
	"github.com/pessom/nerdui/internal/httpjson"
	"github.com/pessom/nerdui/internal/version"
)

// Metrics for Prometheus (#68, ADR-0063), in the text exposition format 0.0.4.

const metricsContentType = "text/plain; version=0.0.4; charset=utf-8"

// metricWriter writes metric families; each family's HELP and TYPE come once, before its
// first sample.
type metricWriter struct {
	w    io.Writer
	seen map[string]bool
	err  error
}

func newMetricWriter(w io.Writer) *metricWriter {
	return &metricWriter{w: w, seen: map[string]bool{}}
}

// gauge writes one sample of a gauge.
func (m *metricWriter) gauge(name, help string, value float64, labels ...string) {
	if m.err != nil {
		return
	}
	if !m.seen[name] {
		m.seen[name] = true
		_, m.err = fmt.Fprintf(m.w, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
	}
	var b strings.Builder
	b.WriteString(name)
	if len(labels) > 0 {
		b.WriteByte('{')
		for i := 0; i+1 < len(labels); i += 2 {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(labels[i])
			b.WriteString(`="`)
			b.WriteString(escapeLabel(labels[i+1]))
			b.WriteByte('"')
		}
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(value, 'g', -1, 64))
	b.WriteByte('\n')
	if m.err == nil {
		_, m.err = io.WriteString(m.w, b.String())
	}
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escapeLabel(v string) string { return labelEscaper.Replace(v) }

// GET /api/v1/environments/{env}/metrics: the host and the inventory of every namespace.
func (h *Handler) environmentMetrics(w http.ResponseWriter, r *http.Request) {
	env := EnvFrom(r.Context())
	sum, err := env.Runtime.System().Summary(r.Context(), false)
	if err != nil {
		httpjson.WriteErr(w, r, h.Logger, err)
		return
	}
	w.Header().Set("Content-Type", metricsContentType)
	m := newMetricWriter(w)
	e := []string{"environment", env.ID}
	sort.Slice(sum.Namespaces, func(i, j int) bool { return sum.Namespaces[i].Name < sum.Namespaces[j].Name })
	for _, ns := range sum.Namespaces {
		l := append(append([]string{}, e...), "namespace", ns.Name)
		for _, s := range []struct {
			state string
			n     int
		}{{"running", ns.Containers.Running}, {"paused", ns.Containers.Paused}, {"stopped", ns.Containers.Stopped}} {
			m.gauge("nerdui_containers", "Containers by state.", float64(s.n), append(l, "state", s.state)...)
		}
		m.gauge("nerdui_containers_unhealthy", "Running containers whose healthcheck fails.", float64(ns.Containers.Unhealthy), l...)
		m.gauge("nerdui_images", "Images.", float64(ns.Images), l...)
		m.gauge("nerdui_volumes", "Volumes.", float64(ns.Volumes), l...)
		m.gauge("nerdui_networks", "Networks.", float64(ns.Networks), l...)
	}
	m.gauge("nerdui_images_size_bytes", "Disk space of the images of all namespaces.", float64(sum.ImagesSize), e...)
	if h.HostMetrics != nil {
		if s, err := h.HostMetrics.Current(); err == nil {
			m.gauge("nerdui_host_cpu_percent", "Busy share of all CPUs since the previous sample, 0 to 100.", s.CPU, e...)
			m.gauge("nerdui_host_cpus", "CPUs of the host.", float64(s.CPUs), e...)
			m.gauge("nerdui_host_load1", "Load average over one minute.", s.Load1, e...)
			m.gauge("nerdui_host_memory_used_bytes", "Memory not available to new programs.", float64(s.MemoryUsed), e...)
			m.gauge("nerdui_host_memory_total_bytes", "Memory of the host.", float64(s.MemoryTotal), e...)
			m.gauge("nerdui_host_swap_used_bytes", "Swap in use.", float64(s.SwapUsed), e...)
			m.gauge("nerdui_host_swap_total_bytes", "Swap of the host.", float64(s.SwapTotal), e...)
			m.gauge("nerdui_host_network_receive_bytes_per_second", "Bytes per second received over the physical interfaces.", s.NetRx, e...)
			m.gauge("nerdui_host_network_transmit_bytes_per_second", "Bytes per second sent over the physical interfaces.", s.NetTx, e...)
			for _, d := range s.Disks {
				l := append(append([]string{}, e...), "path", d.Path)
				m.gauge("nerdui_host_filesystem_size_bytes", "Size of a filesystem nerdui watches.", float64(d.Total), l...)
				m.gauge("nerdui_host_filesystem_used_bytes", "Used space of a filesystem nerdui watches.", float64(d.Used), l...)
			}
		}
	}
	if m.err != nil {
		h.log().Debug("write metrics", "error", m.err)
	}
}

// GET /api/v1/metrics: nerdui itself, its jobs and environments.
func (h *Handler) serverMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", metricsContentType)
	m := newMetricWriter(w)
	m.gauge("nerdui_build_info", "Version of nerdui.", 1, "version", version.Get().Version)
	jobs := map[string]int{"running": 0, "succeeded": 0, "failed": 0, "canceled": 0}
	if h.Jobs != nil {
		for _, j := range h.Jobs.List() {
			jobs[j.Status]++
		}
	}
	for _, s := range sortedKeys(jobs) {
		m.gauge("nerdui_jobs", "Jobs kept by this nerdui, by status.", float64(jobs[s]), "status", s)
	}
	envs := map[[2]string]int{}
	if n := len(h.Envs.List()); n > 0 {
		envs[[2]string{environment.KindLocal, "online"}] = n
	}
	if h.EnvStore != nil && h.Agents != nil {
		stored, err := h.EnvStore.ListEnvironments(r.Context())
		if err != nil {
			httpjson.WriteErr(w, r, h.Logger, err)
			return
		}
		for _, e := range stored {
			info := h.agentInfo(e)
			status := "offline"
			switch {
			case !info.Enrolled:
				status = "not_enrolled"
			case info.Online && !info.Compatible:
				status = "incompatible"
			case info.Online:
				status = "online"
			}
			envs[[2]string{environment.KindAgent, status}]++
		}
	}
	keys := make([][2]string, 0, len(envs))
	for k := range envs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	for _, k := range keys {
		m.gauge("nerdui_environments", "Environments by kind and status.", float64(envs[k]), "kind", k[0], "status", k[1])
	}
	if m.err != nil {
		h.log().Debug("write metrics", "error", m.err)
	}
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

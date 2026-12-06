// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The graph of a project as compose-go loads it (#32): dependencies with their conditions,
// networks and volumes by key with their names on the host, services of profiles too.
func TestProjectGraph(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(file, []byte(`
services:
  web:
    image: nginx:1.27
    depends_on:
      api: { condition: service_started }
    networks: [front]
    ports: ["8080:80"]
  api:
    build: .
    depends_on:
      db: { condition: service_healthy }
    networks: [front, back]
    volumes: ["./conf:/etc/api:ro"]
  db:
    image: postgres:17
    networks: [back]
    volumes: ["pgdata:/var/lib/postgresql/data"]
  debug:
    image: busybox
    profiles: [tools]
networks:
  front: {}
  back: {}
  shared: { external: true, name: proxy }
volumes:
  pgdata: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := loadProject(context.Background(), "shop", dir, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := ProjectGraph(p)
	byName := map[string]GraphService{}
	for _, s := range g.Services {
		byName[s.Name] = s
	}
	if len(g.Services) != 4 || byName["debug"].Profiles[0] != "tools" {
		t.Fatalf("services = %+v", g.Services)
	}
	if d := byName["api"].DependsOn; len(d) != 1 || d[0].Service != "db" || d[0].Condition != "service_healthy" || !d[0].Required {
		t.Errorf("api depends on %+v", d)
	}
	if !byName["api"].Build || len(byName["api"].Networks) != 2 {
		t.Errorf("api = %+v", byName["api"])
	}
	if m := byName["db"].Mounts; len(m) != 1 || m[0].Type != "volume" || m[0].Source != "pgdata" {
		t.Errorf("db mounts %+v", m)
	}
	if m := byName["api"].Mounts; len(m) != 1 || m[0].Type != "bind" || !m[0].ReadOnly {
		t.Errorf("api mounts %+v", m)
	}
	if p := byName["web"].Ports; len(p) != 1 || p[0] != "8080:80/tcp" {
		t.Errorf("web ports %v", p)
	}
	nets := map[string]GraphNetwork{}
	for _, n := range g.Networks {
		nets[n.Key] = n
	}
	if nets["back"].Name != "shop_back" || !nets["shared"].External || nets["shared"].Name != "proxy" {
		t.Errorf("networks %+v", g.Networks)
	}
	if len(g.Volumes) != 1 || g.Volumes[0].Name != "shop_pgdata" {
		t.Errorf("volumes %+v", g.Volumes)
	}
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { SilentWebSocket, fakeApi, json } from "../../test/server";
import { layoutGraph } from "./graph";

const graph = {
  services: [
    {
      name: "web",
      image: "nginx:1.27",
      dependsOn: [{ service: "api", condition: "service_started", required: true }],
      networks: ["front"],
      mounts: [],
      ports: ["8080:80/tcp"],
    },
    {
      name: "api",
      build: true,
      dependsOn: [{ service: "db", condition: "service_healthy", required: true }],
      networks: ["front", "back"],
      mounts: [{ type: "bind", source: "/srv/conf", target: "/etc/api" }],
    },
    {
      name: "db",
      image: "postgres:17",
      dependsOn: [],
      networks: ["back"],
      mounts: [{ type: "volume", source: "pgdata", target: "/var/lib/postgresql/data" }],
    },
  ],
  networks: [
    { key: "front", name: "app_front" },
    { key: "back", name: "app_back" },
    { key: "unused", name: "app_unused" },
  ],
  volumes: [{ key: "pgdata", name: "app_pgdata" }],
};

describe("stack graph layout", () => {
  it("puts services right of what they depend on, resources last", () => {
    const l = layoutGraph(graph);
    const node = (id: string) => l.nodes.find((n) => n.id === id)!;
    expect(node("db").x).toBeLessThan(node("api").x);
    expect(node("api").x).toBeLessThan(node("web").x);
    // Networks and volumes are chips of the services; bind mounts are not shown.
    expect(node("api").chips.map((c) => `${c.kind}:${c.key}`)).toEqual([
      "network:front",
      "network:back",
    ]);
    expect(node("db").chips.map((c) => `${c.kind}:${c.key}`)).toEqual([
      "network:back",
      "volume:pgdata",
    ]);
    expect(l.edges.map((e) => e.kind).sort()).toEqual(["service_healthy", "service_started"]);
  });

  it("survives a dependency cycle", () => {
    const cyc = {
      services: [
        {
          name: "a",
          dependsOn: [{ service: "b", condition: "service_started", required: true }],
          networks: [],
          mounts: [],
        },
        {
          name: "b",
          dependsOn: [{ service: "a", condition: "service_started", required: true }],
          networks: [],
          mounts: [],
        },
      ],
      networks: [],
      volumes: [],
    };
    expect(layoutGraph(cyc).nodes).toHaveLength(2);
  });
});

describe("stack graph tab", () => {
  beforeEach(() => vi.stubGlobal("WebSocket", SilentWebSocket));
  afterEach(() => vi.unstubAllGlobals());

  it("draws the graph and opens a service's container", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments/local/stacks/app": () =>
        json(200, {
          name: "app",
          mode: "managed",
          status: "running",
          composeFile: "compose.yaml",
          path: "/srv/stacks/app",
          containers: 1,
          running: 1,
          services: [
            {
              name: "db",
              defined: true,
              running: 1,
              containers: [{ id: "d1", name: "app-db-1", state: "running" }],
            },
          ],
        }),
      "GET /api/v1/environments/local/stacks/app/graph": () => json(200, graph),
    });
    const { router } = renderApp("/env/local/stacks/app?tab=graph");
    expect(await screen.findByRole("img", { name: "Stack graph" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "network back" }).length).toBeGreaterThan(1);
    // web has no container here: it is not a link.
    expect(screen.queryByRole("button", { name: "service web" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "service db" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/env/local/containers/d1"));
  });
});

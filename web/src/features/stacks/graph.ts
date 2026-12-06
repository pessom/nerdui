// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import type { components } from "../../api/schema";

type StackGraphData = components["schemas"]["StackGraph"];

export type GraphChip = {
  kind: "network" | "volume";
  key: string;
  title: string;
  external?: boolean;
};

export type GraphNode = {
  /** Service name. */
  id: string;
  label: string;
  sub: string;
  title: string;
  /** The networks the service joins and the volumes it mounts. */
  chips: GraphChip[];
  x: number;
  y: number;
  w: number;
  h: number;
};

export type GraphEdge = {
  id: string;
  /** The depends_on condition. */
  kind: string;
  required: boolean;
  title: string;
  /** SVG path data, from the dependent service to its dependency. */
  d: string;
};

export type GraphLayout = { nodes: GraphNode[]; edges: GraphEdge[]; width: number; height: number };

export const NODE_W = 230;
const H = 50;
const CHIPS_H = 26;
const COL = 90;
const ROW = 24;
const PAD = 16;
const LANE = 10;

/**
 * Lays a stack's services out in columns by dependency depth: a service is right of what it
 * depends on, and arrows point to the dependency. Networks and volumes are chips of the
 * services that use them. Cycles, which compose refuses, are cut where they are met.
 */
export function layoutGraph(g: StackGraphData): GraphLayout {
  const services = new Map(g.services.map((s) => [s.name, s]));
  const networks = new Map(g.networks.map((n) => [n.key, n]));
  const volumes = new Map(g.volumes.map((v) => [v.key, v]));
  const depth = new Map<string, number>();
  const visiting = new Set<string>();
  const depthOf = (name: string): number => {
    const known = depth.get(name);
    if (known != null) return known;
    if (visiting.has(name)) return 0;
    visiting.add(name);
    let d = 0;
    for (const dep of services.get(name)?.dependsOn ?? []) {
      if (services.has(dep.service)) d = Math.max(d, depthOf(dep.service) + 1);
    }
    visiting.delete(name);
    depth.set(name, d);
    return d;
  };
  const columns: string[][] = [];
  for (const s of g.services) (columns[depthOf(s.name)] ??= []).push(s.name);

  const nodes: GraphNode[] = [];
  const at = new Map<string, GraphNode>();
  columns.forEach((names, c) => {
    let y = PAD;
    for (const name of [...names].sort()) {
      const s = services.get(name)!;
      const chips: GraphChip[] = [
        ...s.networks.map((key) => ({
          kind: "network" as const,
          key,
          title: `network ${networks.get(key)?.name ?? key}`,
          external: networks.get(key)?.external,
        })),
        ...s.mounts
          .filter((m) => m.type === "volume" && m.source)
          .map((m) => ({
            kind: "volume" as const,
            key: m.source!,
            title: `volume ${volumes.get(m.source!)?.name ?? m.source} at ${m.target}`,
            external: volumes.get(m.source!)?.external,
          })),
      ];
      const profiles = s.profiles?.length ? ` · profile ${s.profiles.join(", ")}` : "";
      const n: GraphNode = {
        id: name,
        label: name,
        sub: (s.image || (s.build ? "built from source" : "")) + profiles,
        title: [name, s.image, s.ports?.length ? `ports ${s.ports.join(", ")}` : ""]
          .filter(Boolean)
          .join("\n"),
        chips,
        x: PAD + c * (NODE_W + COL),
        y,
        w: NODE_W,
        h: H + (chips.length ? CHIPS_H : 0),
      };
      y += n.h + ROW;
      nodes.push(n);
      at.set(name, n);
    }
  });

  // Edges to the next column are curves; longer ones would pass under the nodes between, so
  // they run in lanes above the graph.
  type Pending = Omit<GraphEdge, "d"> & { from: GraphNode; to: GraphNode; long: boolean };
  const pending: Pending[] = [];
  for (const s of g.services) {
    const from = at.get(s.name)!;
    for (const d of s.dependsOn) {
      const to = at.get(d.service);
      if (!to) continue;
      pending.push({
        id: `${s.name}:${d.service}`,
        kind: d.condition,
        required: d.required,
        title: `${s.name} depends on ${d.service} (${d.condition}${d.required ? "" : ", optional"})`,
        from,
        to,
        long: from.x - to.x > NODE_W + COL,
      });
    }
  }
  const lanes = pending.filter((e) => e.long).length;
  const top = lanes ? LANE * lanes + LANE : 0;
  for (const n of nodes) n.y += top;
  let lane = 0;
  const edges: GraphEdge[] = pending.map(({ from, to, long, ...e }) => {
    const x1 = from.x;
    const y1 = from.y + 25;
    const x2 = to.x + to.w;
    const y2 = to.y + 25;
    if (!long) {
      const mx = (x1 + x2) / 2;
      return { ...e, d: `M${x1},${y1} C${mx},${y1} ${mx},${y2} ${x2},${y2}` };
    }
    const ly = PAD / 2 + LANE * lane++;
    const a = x1 - COL / 2; // in the gap left of the dependent
    const b = x2 + COL / 2; // in the gap right of the dependency
    return {
      ...e,
      d: `M${x1},${y1} L${a + 8},${y1} Q${a},${y1} ${a},${y1 - 8} L${a},${ly + 8} Q${a},${ly} ${a - 8},${ly} L${b + 8},${ly} Q${b},${ly} ${b},${ly + 8} L${b},${y2 - 8} Q${b},${y2} ${b - 8},${y2} L${x2},${y2}`,
    };
  });
  const width = nodes.length ? Math.max(...nodes.map((n) => n.x + n.w)) + PAD : 0;
  const height = nodes.length ? Math.max(...nodes.map((n) => n.y + n.h)) + PAD : 0;
  return { nodes, edges, width, height };
}

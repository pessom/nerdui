// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Group,
  Loader,
  Paper,
  ScrollArea,
  Stack,
  Text,
  useMantineTheme,
} from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import type { KeyboardEvent } from "react";
import { api, unwrap, type components } from "../../api/client";
import { layoutGraph, type GraphChip, type GraphLayout, type GraphNode } from "./graph";

type StackGraphData = components["schemas"]["StackGraph"];

const conditionLabel: Record<string, string> = {
  service_healthy: "healthy",
  service_completed_successfully: "completed",
  service_started: "started",
};

/**
 * How a stack's services relate (#32): what each depends on, the networks it joins and the
 * volumes it mounts. A node opens its container, network or volume.
 */
export function StackGraph({
  env,
  namespace,
  name,
  containers,
}: {
  env: string;
  namespace: string;
  name: string;
  /** The first container of each service, to open on a click. */
  containers: Record<string, string | undefined>;
}) {
  const graph = useQuery({
    queryKey: ["env", env, "stacks", namespace, name, "graph"],
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/stacks/{name}/graph", {
          params: { path: { env, name }, query: { namespace } },
        }),
      ),
  });
  if (graph.isPending) return <Loader size="sm" aria-label="Loading graph" />;
  if (graph.isError) return <Alert color="red">{graph.error.message}</Alert>;
  return <GraphView env={env} namespace={namespace} data={graph.data} containers={containers} />;
}

function GraphView({
  env,
  namespace,
  data,
  containers,
}: {
  env: string;
  namespace: string;
  data: StackGraphData;
  containers: Record<string, string | undefined>;
}) {
  const theme = useMantineTheme();
  const navigate = useNavigate();
  const layout: GraphLayout = layoutGraph(data);
  const conditionColor: Record<string, string> = {
    service_healthy: theme.colors.teal[6],
    service_completed_successfully: theme.colors.violet[6],
    service_started: theme.colors.gray[6],
  };
  const chipColor = { network: theme.colors.blue[6], volume: theme.colors.orange[7] };
  const openService = (n: GraphNode) => {
    const id = containers[n.id];
    if (id)
      void navigate({
        to: "/env/$env/containers/$id",
        params: { env, id },
        search: { ns: namespace },
      });
  };
  const openChip = (c: GraphChip) =>
    void navigate({
      to: c.kind === "network" ? "/env/$env/networks" : "/env/$env/volumes",
      params: { env },
      search: { ns: namespace },
    });
  const keys = (e: KeyboardEvent, act: () => void) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      act();
    }
  };
  if (layout.nodes.length === 0) {
    return <Text c="dimmed">The compose file has no services.</Text>;
  }
  return (
    <Stack gap="xs">
      <Paper withBorder p="xs">
        <ScrollArea>
          <svg
            width={layout.width}
            height={layout.height}
            viewBox={`0 0 ${layout.width} ${layout.height}`}
            role="img"
            aria-label="Stack graph"
            style={{ display: "block", fontFamily: theme.fontFamily }}
          >
            <defs>
              {Object.entries(conditionColor).map(([k, c]) => (
                <marker
                  key={k}
                  id={`arrow-${k}`}
                  viewBox="0 0 10 10"
                  refX="9"
                  refY="5"
                  markerWidth="7"
                  markerHeight="7"
                  orient="auto-start-reverse"
                >
                  <path d="M0,0 L10,5 L0,10 z" fill={c} />
                </marker>
              ))}
            </defs>
            {layout.edges.map((e) => {
              const color = conditionColor[e.kind] ?? conditionColor.service_started;
              return (
                <path
                  key={e.id}
                  d={e.d}
                  fill="none"
                  stroke={color}
                  strokeWidth={1.75}
                  strokeDasharray={e.required ? undefined : "5 4"}
                  markerEnd={`url(#arrow-${conditionColor[e.kind] ? e.kind : "service_started"})`}
                >
                  <title>{e.title}</title>
                </path>
              );
            })}
            {layout.nodes.map((n) => {
              const clickable = !!containers[n.id];
              let cx = 10;
              return (
                <g key={n.id} transform={`translate(${n.x},${n.y})`}>
                  <rect
                    width={n.w}
                    height={n.h}
                    rx={6}
                    fill="var(--mantine-color-body)"
                    stroke={theme.colors.gray[5]}
                    strokeWidth={1.5}
                  />
                  <g
                    role={clickable ? "button" : undefined}
                    tabIndex={clickable ? 0 : undefined}
                    aria-label={`service ${n.label}`}
                    onClick={clickable ? () => openService(n) : undefined}
                    onKeyDown={clickable ? (e) => keys(e, () => openService(n)) : undefined}
                    style={{ cursor: clickable ? "pointer" : "default" }}
                  >
                    <rect width={n.w} height={46} fill="transparent" />
                    <text
                      x={10}
                      y={20}
                      fontSize={13}
                      fontWeight={600}
                      fill="var(--mantine-color-text)"
                    >
                      {truncate(n.label, 26)}
                    </text>
                    <text x={10} y={37} fontSize={11} fill="var(--mantine-color-dimmed)">
                      {truncate(n.sub, 34)}
                    </text>
                    <title>{n.title}</title>
                  </g>
                  {n.chips.map((c) => {
                    const label = truncate(c.key, 14);
                    const w = label.length * 6.4 + 14;
                    if (cx + w > n.w - 8) return null;
                    const x = cx;
                    cx += w + 5;
                    return (
                      <g
                        key={`${c.kind}:${c.key}`}
                        transform={`translate(${x},${n.h - 24})`}
                        role="button"
                        tabIndex={0}
                        aria-label={`${c.kind} ${c.key}`}
                        onClick={() => openChip(c)}
                        onKeyDown={(e) => keys(e, () => openChip(c))}
                        style={{ cursor: "pointer" }}
                      >
                        <rect
                          width={w}
                          height={18}
                          rx={9}
                          fill="none"
                          stroke={chipColor[c.kind]}
                          strokeDasharray={c.external ? "3 2" : undefined}
                        />
                        <text x={7} y={13} fontSize={11} fill={chipColor[c.kind]}>
                          {label}
                        </text>
                        <title>{c.title}</title>
                      </g>
                    );
                  })}
                </g>
              );
            })}
          </svg>
        </ScrollArea>
      </Paper>
      <Group gap="md">
        {Object.entries(conditionLabel).map(([k, label]) => (
          <Legend key={k} color={conditionColor[k] ?? ""} label={`depends on, ${label}`} />
        ))}
        <Legend color={theme.colors.gray[6]} label="optional" dash="5 4" />
        <Chip color={chipColor.network} label="network" />
        <Chip color={chipColor.volume} label="volume" />
      </Group>
      <Text size="xs" c="dimmed">
        A service is right of the services it depends on; services in a profile are included.
        Services with the same network chip share that network. A service opens its container, a
        chip the networks or volumes of the namespace.
      </Text>
    </Stack>
  );
}

function Chip({ color, label }: { color: string; label: string }) {
  return (
    <Text
      size="xs"
      c={color}
      style={{ border: `1px solid ${color}`, borderRadius: 9, padding: "0 7px" }}
    >
      {label}
    </Text>
  );
}

function Legend({ color, label, dash }: { color: string; label: string; dash?: string }) {
  return (
    <Group gap={6} wrap="nowrap">
      <svg width={28} height={8} aria-hidden>
        <line x1={0} y1={4} x2={28} y2={4} stroke={color} strokeWidth={2} strokeDasharray={dash} />
      </svg>
      <Text size="xs">{label}</Text>
    </Group>
  );
}

function truncate(s: string, n: number): string {
  return s.length > n ? `${s.slice(0, n - 1)}…` : s;
}

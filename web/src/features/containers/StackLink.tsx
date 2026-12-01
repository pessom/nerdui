// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { getRouteApi } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { RouterAnchor } from "../../components/RouterAnchor";

/** The compose project label nerdctl puts on a stack's containers. */
export const COMPOSE_PROJECT_LABEL = "com.docker.compose.project";

const envRoute = getRouteApi("/_app/env/$env");

/**
 * A link to the stack page of a compose project (#290). Projects started outside nerdui
 * have a stack page too, so every project gets one.
 */
export function StackLink({
  namespace,
  project,
  children,
  fw,
}: {
  namespace: string;
  project: string;
  children?: ReactNode;
  fw?: number;
}) {
  const { env } = envRoute.useParams();
  return (
    <RouterAnchor
      to="/env/$env/stacks/$name"
      params={{ env, name: project }}
      search={{ ns: namespace }}
      size="sm"
      fw={fw}
      title={`Open stack ${project}`}
    >
      {children ?? project}
    </RouterAnchor>
  );
}

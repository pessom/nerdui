// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, redirect } from "@tanstack/react-router";
import { environmentsQuery } from "../api/queries";
import { defaultEnvironment } from "../features/environments/agent";

/**
 * "/" goes to the default environment, or to the Environments page of a server without any
 * (ADR-0062). Without a session the list fails and the _app guard of the environment page
 * asks to sign in.
 */
export const Route = createFileRoute("/")({
  beforeLoad: async ({ context }) => {
    const envs = await context.queryClient
      .ensureQueryData(environmentsQuery)
      .catch(() => undefined);
    const env = envs ? defaultEnvironment(envs) : "local";
    if (!env) throw redirect({ to: "/environments" });
    throw redirect({ to: "/env/$env", params: { env } });
  },
});

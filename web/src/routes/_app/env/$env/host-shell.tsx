// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Badge,
  Button,
  Code,
  Group,
  Loader,
  Paper,
  Stack,
  Text,
  Title,
  useComputedColorScheme,
} from "@mantine/core";
import { IconAlertTriangle, IconPlayerPlay, IconPlayerStop } from "@tabler/icons-react";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { Suspense, lazy, useCallback, useState } from "react";
import { envStatusQuery } from "../../../../api/queries";
import type { ExecState } from "../../../../features/containers/ExecTerminal";
import { useCan } from "../../../../lib/permissions";

const ExecTerminal = lazy(() => import("../../../../features/containers/ExecTerminal"));

/** A root shell on the host of the environment (#67, ADR-0065). */
export const Route = createFileRoute("/_app/env/$env/host-shell")({
  component: HostShellPage,
});

function HostShellPage() {
  const { env } = Route.useParams();
  const can = useCan();
  const status = useQuery(envStatusQuery(env));
  const dark = useComputedColorScheme("light") === "dark";
  const [session, setSession] = useState<number>();
  const [state, setState] = useState<ExecState>({ status: "closed" });
  const onState = useCallback((s: ExecState) => setState(s), []);
  const path = `/api/v1/environments/${encodeURIComponent(env)}/host/shell`;
  const live = session && (state.status === "open" || state.status === "connecting");

  if (!can("host:exec")) {
    return <Alert color="gray">Opening a shell on the host needs the host:exec permission.</Alert>;
  }
  return (
    <Stack>
      <Title order={2}>Host shell</Title>
      {status.data && !status.data.features.hostShell ? (
        <Alert color="gray" title="The host shell is off on this host">
          Start nerdui on the host with <Code>--enable-host-shell</Code> (
          <Code>NERDUI_ENABLE_HOST_SHELL=true</Code>) to allow it; on a remote host, the agent.
        </Alert>
      ) : (
        <>
          <Alert color="red" icon={<IconAlertTriangle />} title="A root shell on the host">
            Commands run as root on {status.data?.name ?? "the host"}, outside any container: they
            can change or break the host. The session is recorded in the audit log with your name.
          </Alert>
          <Group gap="xs">
            {live ? (
              <Button
                size="xs"
                color="red"
                variant="light"
                leftSection={<IconPlayerStop size={14} />}
                onClick={() => {
                  setSession(undefined);
                  setState({ status: "closed" });
                }}
              >
                Disconnect
              </Button>
            ) : (
              <Button
                size="xs"
                leftSection={<IconPlayerPlay size={14} />}
                onClick={() => setSession((s) => (s ?? 0) + 1)}
              >
                {session ? "New session" : "Connect"}
              </Button>
            )}
            <Badge
              variant="light"
              color={state.status === "open" ? "teal" : state.status === "error" ? "red" : "gray"}
            >
              {state.status === "exited" ? `exited (${state.exitCode})` : state.status}
            </Badge>
          </Group>
          <Paper withBorder p={4} h="65vh" style={{ overflow: "hidden" }}>
            {session ? (
              <Suspense fallback={<Loader aria-label="Loading terminal" />}>
                <ExecTerminal key={session} path={path} dark={dark} onState={onState} />
              </Suspense>
            ) : (
              <Text c="dimmed" ta="center" mt="xl">
                Connect to open a shell. It ends when you disconnect or leave the page.
              </Text>
            )}
          </Paper>
        </>
      )}
    </Stack>
  );
}

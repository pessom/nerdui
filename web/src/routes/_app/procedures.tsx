// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Badge,
  Button,
  Group,
  Loader,
  Modal,
  Stack,
  Table,
  Text,
  Title,
  Tooltip,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { IconEdit, IconPlayerPlay, IconPlus, IconTrash } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import { Time } from "../../components/Time";
import { useJobsPanel } from "../../features/jobs/JobsContext";
import { ProcedureEditor } from "../../features/procedures/ProcedureEditor";
import { proceduresKey, proceduresQuery, type Procedure } from "../../features/procedures/queries";
import { useCan } from "../../lib/permissions";

/** Procedures (#83, ADR-0081): stored chains of operations. */
export const Route = createFileRoute("/_app/procedures")({
  component: ProceduresPage,
});

const statusColors: Record<string, string> = { running: "blue", succeeded: "teal", failed: "red" };

function ProceduresPage() {
  const queryClient = useQueryClient();
  const can = useCan();
  const jobs = useJobsPanel();
  const list = useQuery(proceduresQuery);
  const [editing, setEditing] = useState<Procedure | "new" | null>(null);
  const [removing, setRemoving] = useState<Procedure | null>(null);
  const refresh = () => void queryClient.invalidateQueries({ queryKey: proceduresKey });
  const run = useMutation({
    mutationFn: (p: Procedure) =>
      unwrap(api.POST("/api/v1/procedures/{id}/run", { params: { path: { id: p.id } } })),
    onSuccess: ({ job }) => {
      refresh();
      jobs.open(job.id);
    },
    onError: (e) =>
      notifications.show({ color: "red", title: "Cannot run the procedure", message: e.message }),
  });
  const remove = useMutation({
    mutationFn: (p: Procedure) =>
      unwrapEmpty(api.DELETE("/api/v1/procedures/{id}", { params: { path: { id: p.id } } })),
    onSuccess: (_, p) => {
      notifications.show({ message: `Procedure ${p.name} deleted` });
      setRemoving(null);
      refresh();
    },
    onError: (e) =>
      notifications.show({
        color: "red",
        title: "Cannot delete the procedure",
        message: e.message,
      }),
  });

  return (
    <Stack>
      <Group justify="space-between">
        <Title order={2}>Procedures</Title>
        {can("procedures:write") && (
          <Button leftSection={<IconPlus size={16} />} onClick={() => setEditing("new")}>
            New procedure
          </Button>
        )}
      </Group>
      <Text size="sm" c="dimmed">
        A procedure runs stages of steps — deploys, restarts, pulls and builds, scripts on hosts,
        notifications — on one environment or every environment of a group. Run it here, from a
        schedule (Run a procedure) or from a webhook.
      </Text>
      {list.isPending && <Loader size="sm" />}
      {list.isError && (
        <Alert color="red" title="Cannot load procedures">
          {list.error.message}
        </Alert>
      )}
      {list.data?.length === 0 && <Text c="dimmed">No procedures yet.</Text>}
      {!!list.data?.length && (
        <Table.ScrollContainer minWidth={640}>
          <Table verticalSpacing="xs">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Name</Table.Th>
                <Table.Th>Stages</Table.Th>
                <Table.Th>Owner</Table.Th>
                <Table.Th>Last run</Table.Th>
                <Table.Th />
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {list.data.map((p) => (
                <Table.Tr key={p.id}>
                  <Table.Td>
                    <Text fw={500}>{p.name}</Text>
                    {p.description && (
                      <Text size="xs" c="dimmed" lineClamp={2}>
                        {p.description}
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    {p.stages.length} / {p.stages.reduce((n, s) => n + s.steps.length, 0)} steps
                  </Table.Td>
                  <Table.Td>{p.owner}</Table.Td>
                  <Table.Td>
                    {p.lastRunAt ? (
                      <Group gap={6}>
                        <Badge
                          size="sm"
                          variant="light"
                          color={statusColors[p.lastStatus ?? ""] ?? "gray"}
                          style={{ cursor: p.lastJob ? "pointer" : undefined }}
                          onClick={() => p.lastJob && jobs.open(p.lastJob)}
                        >
                          {p.lastStatus}
                        </Badge>
                        <Time value={p.lastRunAt} size="sm" />
                      </Group>
                    ) : (
                      <Text size="sm" c="dimmed">
                        never
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    <Group gap={4} justify="flex-end" wrap="nowrap">
                      {can("procedures:run") && (
                        <Tooltip label="Run now">
                          <ActionIcon
                            variant="subtle"
                            onClick={() => run.mutate(p)}
                            loading={run.isPending && run.variables.id === p.id}
                            aria-label={`Run ${p.name}`}
                          >
                            <IconPlayerPlay size={16} />
                          </ActionIcon>
                        </Tooltip>
                      )}
                      {can("procedures:write") && (
                        <>
                          <Tooltip label="Edit">
                            <ActionIcon
                              variant="subtle"
                              color="gray"
                              onClick={() => setEditing(p)}
                              aria-label={`Edit ${p.name}`}
                            >
                              <IconEdit size={16} />
                            </ActionIcon>
                          </Tooltip>
                          <Tooltip label="Delete">
                            <ActionIcon
                              variant="subtle"
                              color="red"
                              onClick={() => setRemoving(p)}
                              aria-label={`Delete ${p.name}`}
                            >
                              <IconTrash size={16} />
                            </ActionIcon>
                          </Tooltip>
                        </>
                      )}
                    </Group>
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </Table.ScrollContainer>
      )}
      {editing && (
        <ProcedureEditor
          procedure={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
        />
      )}
      <Modal
        opened={!!removing}
        onClose={() => setRemoving(null)}
        title={`Delete procedure ${removing?.name ?? ""}?`}
      >
        <Stack gap="sm">
          <Text size="sm">Schedules and webhooks that run it will fail.</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setRemoving(null)}>
              Cancel
            </Button>
            <Button
              color="red"
              loading={remove.isPending}
              onClick={() => removing && remove.mutate(removing)}
            >
              Delete
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Stack>
  );
}

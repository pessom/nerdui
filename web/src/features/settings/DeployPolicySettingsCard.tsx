// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Button,
  Code,
  Group,
  Modal,
  Paper,
  Select,
  Stack,
  Table,
  Text,
  Textarea,
  Title,
  Tooltip,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { IconPencil, IconTrash } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import { environmentsQuery } from "../../api/queries";
import { parsePatterns } from "./patterns";

const policyKey = ["deploy-policy"] as const;

/**
 * Registry access policies (#95, ADR-0077): the images that may be deployed, for every
 * environment and per environment. Checked before pulling images and creating containers or
 * stacks, automatic deploys included.
 */
export function DeployPolicySettingsCard() {
  const queryClient = useQueryClient();
  const policy = useQuery({
    queryKey: policyKey,
    queryFn: () => unwrap(api.GET("/api/v1/deploy-policy")),
  });
  const envs = useQuery(environmentsQuery);
  const [global, setGlobal] = useState<string>();
  const [editing, setEditing] = useState<{ env: string | null; text: string }>();
  if (global === undefined && policy.data) {
    setGlobal(policy.data.global.allowedImages.join("\n"));
  }
  const invalidate = () => void queryClient.invalidateQueries({ queryKey: policyKey });
  const saveGlobal = useMutation({
    mutationFn: (allowedImages: string[]) =>
      unwrap(api.PUT("/api/v1/deploy-policy", { body: { allowedImages } })),
    onSuccess: (g) => {
      setGlobal(g.allowedImages.join("\n"));
      invalidate();
      notifications.show({ color: "teal", message: "Allowed images saved" });
    },
  });
  const saveEnv = useMutation({
    mutationFn: ({ env, allowedImages }: { env: string; allowedImages: string[] }) =>
      unwrap(
        api.PUT("/api/v1/deploy-policy/environments/{env}", {
          params: { path: { env } },
          body: { allowedImages },
        }),
      ),
    onSuccess: () => {
      setEditing(undefined);
      invalidate();
    },
  });
  const removeEnv = useMutation({
    mutationFn: (env: string) =>
      unwrapEmpty(
        api.DELETE("/api/v1/deploy-policy/environments/{env}", { params: { path: { env } } }),
      ),
    onSuccess: invalidate,
  });
  const names = new Map((envs.data ?? []).map((e) => [e.id, e.name]));
  const overridden = new Set(policy.data?.environments.map((e) => e.environment));
  const available = (envs.data ?? [])
    .filter((e) => !overridden.has(e.id))
    .map((e) => ({ value: e.id, label: e.name }));

  return (
    <Paper withBorder p="md" component="section" aria-label="Allowed images">
      <Stack>
        <Title order={4}>Allowed images</Title>
        <Text size="sm" c="dimmed">
          Images from other sources cannot be pulled or deployed, by people or by automatic deploys
          and updates; what already runs is left alone. One entry per line: a registry (
          <Code>ghcr.io</Code>), a namespace (<Code>ghcr.io/acme</Code>) or a repository (
          <Code>nginx</Code>, <Code>registry.example.com:5000/app</Code>), each with everything
          below it; <Code>*</Code> matches within a segment. Empty: every image.
        </Text>
        {policy.isError && <Alert color="red">{policy.error.message}</Alert>}
        {global !== undefined && (
          <form
            onSubmit={(ev) => {
              ev.preventDefault();
              saveGlobal.mutate(parsePatterns(global));
            }}
          >
            <Stack gap="xs">
              <Textarea
                label="Every environment"
                placeholder={"(any image)\ndocker.io/library\nghcr.io/acme"}
                autosize
                minRows={3}
                value={global}
                onChange={(e) => setGlobal(e.currentTarget.value)}
              />
              {saveGlobal.isError && <Alert color="red">{saveGlobal.error.message}</Alert>}
              <Group justify="flex-end">
                <Button type="submit" variant="default" loading={saveGlobal.isPending}>
                  Save
                </Button>
              </Group>
            </Stack>
          </form>
        )}
        {policy.data && policy.data.environments.length > 0 && (
          <Table verticalSpacing={4} aria-label="Environments with their own allowed images">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Environment</Table.Th>
                <Table.Th>Allowed images</Table.Th>
                <Table.Th />
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {policy.data.environments.map((e) => (
                <Table.Tr key={e.environment}>
                  <Table.Td>{names.get(e.environment) ?? e.environment}</Table.Td>
                  <Table.Td>
                    {e.allowedImages.length === 0 ? (
                      <Text size="sm" c="dimmed">
                        any image
                      </Text>
                    ) : (
                      <Text size="sm">{e.allowedImages.join(", ")}</Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    <Group gap={4} justify="flex-end" wrap="nowrap">
                      <Tooltip label="Edit">
                        <ActionIcon
                          variant="subtle"
                          aria-label={`Edit the allowed images of ${e.environment}`}
                          onClick={() =>
                            setEditing({ env: e.environment, text: e.allowedImages.join("\n") })
                          }
                        >
                          <IconPencil size={16} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Use the global list">
                        <ActionIcon
                          variant="subtle"
                          color="red"
                          aria-label={`Use the global list on ${e.environment}`}
                          loading={removeEnv.isPending && removeEnv.variables === e.environment}
                          onClick={() => removeEnv.mutate(e.environment)}
                        >
                          <IconTrash size={16} />
                        </ActionIcon>
                      </Tooltip>
                    </Group>
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        )}
        {removeEnv.isError && <Alert color="red">{removeEnv.error.message}</Alert>}
        {available.length > 0 && (
          <Group>
            <Button variant="light" onClick={() => setEditing({ env: null, text: "" })}>
              Set for one environment
            </Button>
          </Group>
        )}
      </Stack>
      <Modal
        opened={!!editing}
        onClose={() => setEditing(undefined)}
        title="Allowed images of an environment"
      >
        {editing && (
          <form
            onSubmit={(ev) => {
              ev.preventDefault();
              if (editing.env) {
                saveEnv.mutate({ env: editing.env, allowedImages: parsePatterns(editing.text) });
              }
            }}
          >
            <Stack gap="xs">
              {overridden.has(editing.env ?? "") ? (
                <Text fw={500}>{names.get(editing.env ?? "") ?? editing.env}</Text>
              ) : (
                <Select
                  label="Environment"
                  data={available}
                  value={editing.env}
                  allowDeselect={false}
                  onChange={(v) => setEditing({ ...editing, env: v })}
                />
              )}
              <Textarea
                label="Allowed images"
                description="Replaces the global list on this environment. Empty: every image."
                autosize
                minRows={3}
                value={editing.text}
                onChange={(e) => setEditing({ ...editing, text: e.currentTarget.value })}
              />
              {saveEnv.isError && <Alert color="red">{saveEnv.error.message}</Alert>}
              <Group justify="flex-end">
                <Button type="submit" disabled={!editing.env} loading={saveEnv.isPending}>
                  Save
                </Button>
              </Group>
            </Stack>
          </form>
        )}
      </Modal>
    </Paper>
  );
}

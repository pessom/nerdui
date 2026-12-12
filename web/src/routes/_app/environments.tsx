// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Anchor,
  Badge,
  Button,
  Code,
  CopyButton,
  Group,
  Loader,
  Modal,
  Stack,
  Table,
  Tabs,
  Text,
  TextInput,
  Title,
  Tooltip,
} from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { notifications } from "@mantine/notifications";
import {
  IconCheck,
  IconCopy,
  IconKey,
  IconPencil,
  IconPlus,
  IconRefresh,
  IconTag,
  IconTrash,
} from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import { environmentsQuery, keys, type Enrolment, type Environment } from "../../api/queries";
import { RouterAnchor } from "../../components/RouterAnchor";
import { Time } from "../../components/Time";
import { Configs } from "../../features/environments/Configs";
import { EnvironmentGroups, TagsDialog } from "../../features/environments/EnvironmentGroups";
import { agentState, joinCommand } from "../../features/environments/agent";
import { docsUrl } from "../../lib/docs";
import { allows } from "../../lib/permissions";

/** Remote environments served by nerdui agents (#69, #70, ADR-0062). */
export const Route = createFileRoute("/_app/environments")({
  component: EnvironmentsPage,
});

function EnvironmentsPage() {
  const { session } = Route.useRouteContext();
  const write = allows(session, "environments:write");
  const envs = useQuery({ ...environmentsQuery, refetchInterval: 10_000 });
  const queryClient = useQueryClient();
  const [adding, add] = useDisclosure();
  const [editing, setEditing] = useState<Environment>();
  const [removing, setRemoving] = useState<Environment>();
  const [tagging, setTagging] = useState<Environment>();
  const [enrolment, setEnrolment] = useState<{ env: Environment; enrolment: Enrolment }>();
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.environments });

  const newToken = useMutation({
    mutationFn: async (e: Environment) => ({
      env: e,
      enrolment: await unwrap(
        api.POST("/api/v1/environments/{env}/enrolment", { params: { path: { env: e.id } } }),
      ),
    }),
    onSuccess: setEnrolment,
  });
  // Rotating an agent's key (ADR-0073).
  const rotate = useMutation({
    mutationFn: (e: Environment) =>
      unwrap(api.POST("/api/v1/environments/{env}/agent-key", { params: { path: { env: e.id } } })),
    onSuccess: (e) => {
      void refresh();
      notifications.show({ color: "teal", message: `The key of ${e.name}'s agent was rotated` });
    },
  });

  return (
    <Stack>
      <Group justify="space-between">
        <Title order={2}>Environments</Title>
        {write && (
          <Button leftSection={<IconPlus size={16} />} onClick={add.open}>
            Add environment
          </Button>
        )}
      </Group>
      <Text size="sm" c="dimmed">
        Other hosts run <Code>nerdui agent</Code>, which connects to this server; they need no open
        port. See the{" "}
        <Anchor href={docsUrl("remote-environments.md")} target="_blank" rel="noopener noreferrer">
          remote environments guide
        </Anchor>
        .
      </Text>
      {envs.isPending && <Loader aria-label="Loading" />}
      {envs.isError && (
        <Alert color="red" title="Cannot list environments">
          {envs.error.message}
        </Alert>
      )}
      {rotate.isError && (
        <Alert color="red" title="Cannot rotate the agent's key">
          {rotate.error.message}
        </Alert>
      )}
      {newToken.isError && (
        <Alert color="red" title="Cannot create a token">
          {newToken.error.message}
        </Alert>
      )}
      {envs.data && (
        <Tabs defaultValue="environments" keepMounted={false}>
          <Tabs.List mb="md">
            <Tabs.Tab value="environments">Environments</Tabs.Tab>
            <Tabs.Tab value="groups">Groups</Tabs.Tab>
            {allows(session, "stacks:read") && <Tabs.Tab value="configs">Configs</Tabs.Tab>}
          </Tabs.List>
          <Tabs.Panel value="configs">
            <Configs write={allows(session, "stacks:write")} />
          </Tabs.Panel>
          <Tabs.Panel value="groups">
            <EnvironmentGroups
              envs={envs.data}
              write={write}
              deploy={allows(session, "stacks:write") && allows(session, "stacks:deploy")}
              scripts={allows(session, "host:exec") && allows(session, "settings:write")}
            />
          </Tabs.Panel>
          <Tabs.Panel value="environments">
            <Table striped verticalSpacing="xs">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Name</Table.Th>
                  <Table.Th>ID</Table.Th>
                  <Table.Th>Status</Table.Th>
                  <Table.Th>Tags</Table.Th>
                  <Table.Th>Agent version</Table.Th>
                  <Table.Th>Last seen</Table.Th>
                  <Table.Th w={170} />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {envs.data.map((e) => {
                  const state = agentState(e);
                  return (
                    <Table.Tr key={e.id}>
                      <Table.Td>
                        <RouterAnchor to="/env/$env" params={{ env: e.id }} size="sm" fw={500}>
                          {e.name}
                        </RouterAnchor>
                      </Table.Td>
                      <Table.Td>
                        <Code>{e.id}</Code>
                      </Table.Td>
                      <Table.Td>
                        <Badge variant="light" color={state.color}>
                          {state.label}
                        </Badge>
                      </Table.Td>
                      <Table.Td>
                        <Group gap={4}>
                          {e.tags.map((t) => (
                            <Badge key={t} variant="outline" size="sm">
                              {t}
                            </Badge>
                          ))}
                        </Group>
                      </Table.Td>
                      <Table.Td>
                        <Text size="sm">{e.agent?.version || "—"}</Text>
                      </Table.Td>
                      <Table.Td>
                        {e.agent?.online ? (
                          <Text size="sm">now</Text>
                        ) : e.agent?.lastSeenAt ? (
                          <Time value={e.agent.lastSeenAt} />
                        ) : (
                          <Text size="sm">—</Text>
                        )}
                      </Table.Td>
                      <Table.Td>
                        {write && (
                          <Group gap={4} wrap="nowrap" justify="flex-end">
                            <Tooltip label="Tags">
                              <ActionIcon
                                variant="subtle"
                                color="gray"
                                aria-label={`Tags of ${e.name}`}
                                onClick={() => setTagging(e)}
                              >
                                <IconTag size={16} />
                              </ActionIcon>
                            </Tooltip>
                            {e.kind === "agent" && (
                              <>
                                <Tooltip
                                  label={
                                    e.agent?.keyRotatedAt
                                      ? `Rotate the agent's key (last ${new Date(e.agent.keyRotatedAt).toLocaleDateString()})`
                                      : "Rotate the agent's key"
                                  }
                                >
                                  <ActionIcon
                                    variant="subtle"
                                    color="gray"
                                    aria-label={`Rotate the key of ${e.name}`}
                                    disabled={!e.agent?.online}
                                    loading={rotate.isPending && rotate.variables?.id === e.id}
                                    onClick={() => rotate.mutate(e)}
                                  >
                                    <IconRefresh size={16} />
                                  </ActionIcon>
                                </Tooltip>
                                <Tooltip label="New enrolment token">
                                  <ActionIcon
                                    variant="subtle"
                                    color="gray"
                                    aria-label={`New token for ${e.name}`}
                                    loading={newToken.isPending && newToken.variables?.id === e.id}
                                    onClick={() => newToken.mutate(e)}
                                  >
                                    <IconKey size={16} />
                                  </ActionIcon>
                                </Tooltip>
                                <Tooltip label="Edit">
                                  <ActionIcon
                                    variant="subtle"
                                    color="gray"
                                    aria-label={`Edit ${e.name}`}
                                    onClick={() => setEditing(e)}
                                  >
                                    <IconPencil size={16} />
                                  </ActionIcon>
                                </Tooltip>
                                <Tooltip label="Remove">
                                  <ActionIcon
                                    variant="subtle"
                                    color="red"
                                    aria-label={`Remove ${e.name}`}
                                    onClick={() => setRemoving(e)}
                                  >
                                    <IconTrash size={16} />
                                  </ActionIcon>
                                </Tooltip>
                              </>
                            )}
                          </Group>
                        )}
                      </Table.Td>
                    </Table.Tr>
                  );
                })}
              </Table.Tbody>
            </Table>
          </Tabs.Panel>
        </Tabs>
      )}
      <TagsDialog env={tagging} envs={envs.data ?? []} onClose={() => setTagging(undefined)} />
      <EnvironmentDialog
        opened={adding || !!editing}
        env={editing}
        onClose={() => {
          add.close();
          setEditing(undefined);
        }}
        onCreated={(env, en) => {
          void refresh();
          setEnrolment({ env, enrolment: en });
        }}
        onSaved={() => void refresh()}
      />
      <EnrolmentDialog value={enrolment} onClose={() => setEnrolment(undefined)} />
      <RemoveEnvironmentDialog
        env={removing}
        onClose={() => setRemoving(undefined)}
        onRemoved={() => void refresh()}
      />
    </Stack>
  );
}

function EnvironmentDialog({
  opened,
  env,
  onClose,
  onCreated,
  onSaved,
}: {
  opened: boolean;
  /** Set to edit an environment; unset to add one. */
  env?: Environment;
  onClose: () => void;
  onCreated: (env: Environment, enrolment: Enrolment) => void;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({ id: "", name: "", defaultNamespace: "" });
  const [shownFor, setShownFor] = useState<string>();
  // Reset the form whenever the dialog opens for another environment (or for a new one).
  const key = opened ? (env?.id ?? "+") : undefined;
  if (key !== shownFor) {
    setShownFor(key);
    setForm({
      id: env?.id ?? "",
      name: env?.name ?? "",
      defaultNamespace: env?.defaultNamespace ?? "",
    });
  }
  const save = useMutation({
    mutationFn: async () => {
      if (env) {
        await unwrap(
          api.PATCH("/api/v1/environments/{env}", {
            params: { path: { env: env.id } },
            body: { name: form.name, defaultNamespace: form.defaultNamespace },
          }),
        );
        return undefined;
      }
      return unwrap(api.POST("/api/v1/environments", { body: form }));
    },
    onSuccess: (created) => {
      if (created) onCreated(created.environment, created.enrolment);
      else onSaved();
      onClose();
    },
  });
  return (
    <Modal
      opened={opened}
      onClose={onClose}
      title={env ? `Edit ${env.name}` : "Add environment"}
      size="lg"
    >
      <form
        onSubmit={(ev) => {
          ev.preventDefault();
          save.mutate();
        }}
      >
        <Stack>
          {!env && (
            <TextInput
              label="ID"
              description="Used in URLs: lowercase letters, digits and dashes, e.g. web-1"
              required
              value={form.id}
              onChange={(e) => setForm({ ...form, id: e.currentTarget.value })}
            />
          )}
          <TextInput
            label="Name"
            required
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.currentTarget.value })}
          />
          <TextInput
            label="Default namespace"
            placeholder="default"
            description={env ? "Taken by the agent when it joins." : undefined}
            value={form.defaultNamespace}
            onChange={(e) => setForm({ ...form, defaultNamespace: e.currentTarget.value })}
          />
          {save.isError && (
            <Alert color="red" title="Cannot save">
              {save.error.message}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={save.isPending}>
              {env ? "Save" : "Add"}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}

function EnrolmentDialog({
  value,
  onClose,
}: {
  value?: { env: Environment; enrolment: Enrolment };
  onClose: () => void;
}) {
  const command = value ? joinCommand(value.enrolment) : "";
  return (
    <Modal
      opened={!!value}
      onClose={onClose}
      title={value ? `Enrol ${value.env.name}` : ""}
      size="xl"
    >
      {value && (
        <Stack>
          <Text size="sm">
            Install nerdui on the host from the release archive for its nerdctl version, then run as
            root:
          </Text>
          <Group gap="xs" wrap="nowrap" align="flex-start">
            <Code block style={{ flex: 1, wordBreak: "break-all", whiteSpace: "pre-wrap" }}>
              {command}
            </Code>
            <CopyButton value={command}>
              {({ copied, copy }) => (
                <Tooltip label={copied ? "Copied" : "Copy"}>
                  <ActionIcon variant="subtle" aria-label="Copy command" onClick={copy}>
                    {copied ? <IconCheck size={16} /> : <IconCopy size={16} />}
                  </ActionIcon>
                </Tooltip>
              )}
            </CopyButton>
          </Group>
          <Text size="sm">
            Then start it: <Code>sudo systemctl enable --now nerdui-agent</Code> (unit in{" "}
            <Code>deploy/systemd</Code> of the archive).
          </Text>
          <Alert color="yellow">
            The token is shown only now. It works once, until{" "}
            <Time value={value.enrolment.expiresAt} />.
            {!value.enrolment.fingerprint &&
              " The server's certificate is checked with the host's CAs, so it must be trusted there."}
          </Alert>
          <Group justify="flex-end">
            <Button onClick={onClose}>Done</Button>
          </Group>
        </Stack>
      )}
    </Modal>
  );
}

function RemoveEnvironmentDialog({
  env,
  onClose,
  onRemoved,
}: {
  env?: Environment;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const remove = useMutation({
    mutationFn: (e: Environment) =>
      unwrapEmpty(api.DELETE("/api/v1/environments/{env}", { params: { path: { env: e.id } } })),
    onSuccess: () => {
      onRemoved();
      onClose();
    },
  });
  return (
    <Modal opened={!!env} onClose={onClose} title={env ? `Remove ${env.name}?` : ""}>
      {env && (
        <Stack>
          <Text size="sm">
            The agent&apos;s key is revoked and its connection closed. Containers on the host keep
            running; stop the agent there with <Code>systemctl disable --now nerdui-agent</Code>.
          </Text>
          {remove.isError && (
            <Alert color="red" title="Cannot remove">
              {remove.error.message}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button color="red" loading={remove.isPending} onClick={() => remove.mutate(env)}>
              Remove
            </Button>
          </Group>
        </Stack>
      )}
    </Modal>
  );
}

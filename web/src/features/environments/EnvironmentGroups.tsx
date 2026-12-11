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
  MultiSelect,
  NumberInput,
  SegmentedControl,
  Stack,
  Switch,
  Table,
  TagsInput,
  Text,
  TextInput,
  Textarea,
  Tooltip,
} from "@mantine/core";
import { IconPencil, IconPlus, IconRocket, IconTerminal2, IconTrash } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import {
  environmentGroupsQuery,
  keys,
  type Environment,
  type EnvironmentGroup,
} from "../../api/queries";
import { useJobsPanel } from "../jobs/JobsContext";
import { GroupScriptDialog } from "./GroupScriptDialog";

/** Every tag used by an environment, for suggestions. */
function knownTags(envs: Environment[]): string[] {
  return [...new Set(envs.flatMap((e) => e.tags))].sort();
}

/** Groups of environments, static or by tags (#103, ADR-0069). */
export function EnvironmentGroups({
  envs,
  write,
  deploy,
  scripts,
}: {
  envs: Environment[];
  /** May change groups (environments:write). */
  write: boolean;
  /** May deploy stacks to a group (stacks:write and stacks:deploy). */
  deploy: boolean;
  /** May run scripts on the hosts (host:exec and settings:write). */
  scripts: boolean;
}) {
  const groups = useQuery(environmentGroupsQuery);
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState<EnvironmentGroup | "new">();
  const [removing, setRemoving] = useState<EnvironmentGroup>();
  const [deploying, setDeploying] = useState<EnvironmentGroup>();
  const [scripting, setScripting] = useState<EnvironmentGroup>();
  const names = new Map(envs.map((e) => [e.id, e.name]));
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.environmentGroups });

  return (
    <Stack>
      <Group justify="space-between">
        <Text size="sm" c="dimmed">
          Group environments by hand or by their tags, to act on several hosts at once.
        </Text>
        {write && (
          <Button
            leftSection={<IconPlus size={16} />}
            variant="light"
            onClick={() => setEditing("new")}
          >
            Add group
          </Button>
        )}
      </Group>
      {groups.isPending && <Loader aria-label="Loading groups" />}
      {groups.isError && (
        <Alert color="red" title="Cannot list groups">
          {groups.error.message}
        </Alert>
      )}
      {groups.data?.length === 0 && (
        <Text size="sm" c="dimmed">
          No groups yet.
        </Text>
      )}
      {groups.data && groups.data.length > 0 && (
        <Table striped verticalSpacing="xs">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Name</Table.Th>
              <Table.Th>Members by</Table.Th>
              <Table.Th>Environments</Table.Th>
              <Table.Th w={140} />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {groups.data.map((g) => (
              <Table.Tr key={g.id}>
                <Table.Td>
                  <Text size="sm" fw={500}>
                    {g.name}
                  </Text>
                  {g.description && (
                    <Text size="xs" c="dimmed">
                      {g.description}
                    </Text>
                  )}
                </Table.Td>
                <Table.Td>
                  {g.kind === "static" ? (
                    <Text size="sm">choice</Text>
                  ) : (
                    <Group gap={4}>
                      <Text size="sm">{g.matchAll ? "all of" : "any of"}</Text>
                      {g.tags.map((t) => (
                        <Badge key={t} variant="outline" size="sm">
                          {t}
                        </Badge>
                      ))}
                    </Group>
                  )}
                </Table.Td>
                <Table.Td>
                  {g.members.length === 0 ? (
                    <Text size="sm" c="dimmed">
                      none
                    </Text>
                  ) : (
                    <Group gap={4}>
                      {g.members.map((m) => (
                        <Badge key={m} variant="light" size="sm">
                          {names.get(m) ?? m}
                        </Badge>
                      ))}
                    </Group>
                  )}
                </Table.Td>
                <Table.Td>
                  <Group gap={4} wrap="nowrap" justify="flex-end">
                    {deploy && (
                      <Tooltip label="Deploy a stack">
                        <ActionIcon
                          variant="subtle"
                          aria-label={`Deploy a stack to ${g.name}`}
                          disabled={g.members.length === 0}
                          onClick={() => setDeploying(g)}
                        >
                          <IconRocket size={16} />
                        </ActionIcon>
                      </Tooltip>
                    )}
                    {scripts && (
                      <Tooltip label="Run a script">
                        <ActionIcon
                          variant="subtle"
                          aria-label={`Run a script on ${g.name}`}
                          disabled={g.members.length === 0}
                          onClick={() => setScripting(g)}
                        >
                          <IconTerminal2 size={16} />
                        </ActionIcon>
                      </Tooltip>
                    )}
                    {write && (
                      <>
                        <Tooltip label="Edit">
                          <ActionIcon
                            variant="subtle"
                            color="gray"
                            aria-label={`Edit group ${g.name}`}
                            onClick={() => setEditing(g)}
                          >
                            <IconPencil size={16} />
                          </ActionIcon>
                        </Tooltip>
                        <Tooltip label="Remove">
                          <ActionIcon
                            variant="subtle"
                            color="red"
                            aria-label={`Remove group ${g.name}`}
                            onClick={() => setRemoving(g)}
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
      )}
      <GroupDialog
        value={editing}
        envs={envs}
        onClose={() => setEditing(undefined)}
        onSaved={() => void refresh()}
      />
      <DeployDialog group={deploying} names={names} onClose={() => setDeploying(undefined)} />
      <GroupScriptDialog group={scripting} names={names} onClose={() => setScripting(undefined)} />
      <RemoveGroupDialog
        group={removing}
        onClose={() => setRemoving(undefined)}
        onRemoved={() => void refresh()}
      />
    </Stack>
  );
}

type Form = {
  name: string;
  description: string;
  kind: "static" | "dynamic";
  environments: string[];
  tags: string[];
  matchAll: boolean;
};

function GroupDialog({
  value,
  envs,
  onClose,
  onSaved,
}: {
  /** A group to edit, "new" to add one, unset when closed. */
  value?: EnvironmentGroup | "new";
  envs: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const group = value === "new" ? undefined : value;
  const [form, setForm] = useState<Form>();
  const [shownFor, setShownFor] = useState<string>();
  const key = value === undefined ? undefined : (group?.id.toString() ?? "+");
  if (key !== shownFor) {
    setShownFor(key);
    setForm({
      name: group?.name ?? "",
      description: group?.description ?? "",
      kind: group?.kind ?? "dynamic",
      environments: group?.environments ?? [],
      tags: group?.tags ?? [],
      matchAll: group?.matchAll ?? false,
    });
  }
  const save = useMutation({
    mutationFn: (f: Form) => {
      const body = {
        ...f,
        environments: f.kind === "static" ? f.environments : [],
        tags: f.kind === "dynamic" ? f.tags : [],
      };
      return group
        ? unwrap(
            api.PUT("/api/v1/environment-groups/{id}", {
              params: { path: { id: group.id } },
              body,
            }),
          )
        : unwrap(api.POST("/api/v1/environment-groups", { body }));
    },
    onSuccess: () => {
      onSaved();
      onClose();
    },
  });
  const set = (patch: Partial<Form>) => form && setForm({ ...form, ...patch });
  return (
    <Modal
      opened={value !== undefined}
      onClose={onClose}
      title={group ? `Edit group ${group.name}` : "Add group"}
      size="lg"
    >
      {form && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            save.mutate(form);
          }}
        >
          <Stack>
            <TextInput
              label="Name"
              required
              value={form.name}
              onChange={(e) => set({ name: e.currentTarget.value })}
            />
            <Textarea
              label="Description"
              autosize
              minRows={1}
              value={form.description}
              onChange={(e) => set({ description: e.currentTarget.value })}
            />
            <Stack gap={4}>
              <Text size="sm" fw={500}>
                Members
              </Text>
              <SegmentedControl
                aria-label="Members"
                value={form.kind}
                onChange={(v) => set({ kind: v as Form["kind"] })}
                data={[
                  { value: "dynamic", label: "By tags" },
                  { value: "static", label: "Chosen environments" },
                ]}
              />
            </Stack>
            {form.kind === "static" ? (
              <MultiSelect
                label="Environments"
                searchable
                data={envs.map((e) => ({ value: e.id, label: e.name }))}
                value={form.environments}
                onChange={(v) => set({ environments: v })}
              />
            ) : (
              <>
                <TagsInput
                  label="Tags"
                  description="Environments with these tags are members, also those tagged later."
                  data={knownTags(envs)}
                  value={form.tags}
                  onChange={(v) => set({ tags: v })}
                />
                <Switch
                  label="An environment needs every tag"
                  checked={form.matchAll}
                  onChange={(e) => set({ matchAll: e.currentTarget.checked })}
                />
              </>
            )}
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
                {group ? "Save" : "Add"}
              </Button>
            </Group>
          </Stack>
        </form>
      )}
    </Modal>
  );
}

function RemoveGroupDialog({
  group,
  onClose,
  onRemoved,
}: {
  group?: EnvironmentGroup;
  onClose: () => void;
  onRemoved: () => void;
}) {
  const remove = useMutation({
    mutationFn: (g: EnvironmentGroup) =>
      unwrapEmpty(
        api.DELETE("/api/v1/environment-groups/{id}", { params: { path: { id: g.id } } }),
      ),
    onSuccess: () => {
      onRemoved();
      onClose();
    },
  });
  return (
    <Modal opened={!!group} onClose={onClose} title={group ? `Remove group ${group.name}?` : ""}>
      {group && (
        <Stack>
          <Text size="sm">The environments in it are not changed.</Text>
          {remove.isError && (
            <Alert color="red" title="Cannot remove">
              {remove.error.message}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button color="red" loading={remove.isPending} onClick={() => remove.mutate(group)}>
              Remove
            </Button>
          </Group>
        </Stack>
      )}
    </Modal>
  );
}

/** Edits the tags of an environment. */
export function TagsDialog({
  env,
  envs,
  onClose,
}: {
  env?: Environment;
  envs: Environment[];
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [tags, setTags] = useState<string[]>([]);
  const [shownFor, setShownFor] = useState<string>();
  if (env?.id !== shownFor) {
    setShownFor(env?.id);
    setTags(env?.tags ?? []);
  }
  const save = useMutation({
    mutationFn: (e: Environment) =>
      unwrap(
        api.PUT("/api/v1/environments/{env}/tags", {
          params: { path: { env: e.id } },
          body: { tags },
        }),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.environments });
      void queryClient.invalidateQueries({ queryKey: keys.environmentGroups });
      onClose();
    },
  });
  return (
    <Modal opened={!!env} onClose={onClose} title={env ? `Tags of ${env.name}` : ""}>
      {env && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            save.mutate(env);
          }}
        >
          <Stack>
            <TagsInput
              label="Tags"
              description="Lowercase letters, digits and . _ : = -, e.g. prod or region=eu."
              data={knownTags(envs)}
              value={tags}
              onChange={setTags}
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
                Save
              </Button>
            </Group>
          </Stack>
        </form>
      )}
    </Modal>
  );
}

type DeployForm = {
  stack: string;
  namespace: string;
  compose: string;
  env: string;
  prePull: boolean;
  parallel: number;
  retries: number;
  removeOrphans: boolean;
};

const emptyDeploy: DeployForm = {
  stack: "",
  namespace: "",
  compose: "",
  env: "",
  prePull: true,
  parallel: 1,
  retries: 1,
  removeOrphans: false,
};

/** Deploys a stack to every environment of a group (#104, ADR-0070). */
function DeployDialog({
  group,
  names,
  onClose,
}: {
  group?: EnvironmentGroup;
  names: Map<string, string>;
  onClose: () => void;
}) {
  const panel = useJobsPanel();
  const queryClient = useQueryClient();
  const [form, setForm] = useState<DeployForm>(emptyDeploy);
  const set = (patch: Partial<DeployForm>) => setForm({ ...form, ...patch });
  const start = useMutation({
    mutationFn: (g: EnvironmentGroup) =>
      unwrap(
        api.POST("/api/v1/environment-groups/{id}/deploy", {
          params: { path: { id: g.id } },
          body: form,
        }),
      ),
    onSuccess: async ({ job }) => {
      await queryClient.invalidateQueries({ queryKey: keys.jobs });
      close();
      panel.open(job.id);
    },
  });
  const close = () => {
    setForm(emptyDeploy);
    start.reset();
    onClose();
  };
  return (
    <Modal
      opened={!!group}
      onClose={close}
      title={group ? `Deploy a stack to ${group.name}` : ""}
      size="xl"
    >
      {group && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            start.mutate(group);
          }}
        >
          <Stack>
            <Text size="sm">
              To {group.members.map((m) => names.get(m) ?? m).join(", ")}. The stack is created on
              each host, or its compose file replaced, then deployed.
            </Text>
            <Group grow align="flex-start">
              <TextInput
                label="Stack"
                required
                autoComplete="off"
                value={form.stack}
                onChange={(e) => set({ stack: e.currentTarget.value })}
              />
              <TextInput
                label="Namespace"
                placeholder="Each host's default"
                autoComplete="off"
                value={form.namespace}
                onChange={(e) => set({ namespace: e.currentTarget.value })}
              />
            </Group>
            <Textarea
              label="Compose file"
              required
              autosize
              minRows={8}
              maxRows={20}
              styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
              value={form.compose}
              onChange={(e) => set({ compose: e.currentTarget.value })}
            />
            <Textarea
              label=".env file"
              description="Empty keeps the .env file of each host."
              autosize
              minRows={2}
              maxRows={10}
              styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
              value={form.env}
              onChange={(e) => set({ env: e.currentTarget.value })}
            />
            <Group grow align="flex-start">
              <NumberInput
                label="Hosts at once"
                min={1}
                max={10}
                value={form.parallel}
                onChange={(v) => set({ parallel: typeof v === "number" ? v : 1 })}
              />
              <NumberInput
                label="Retries per host"
                description="10 seconds apart"
                min={0}
                max={5}
                value={form.retries}
                onChange={(v) => set({ retries: typeof v === "number" ? v : 0 })}
              />
            </Group>
            <Switch
              label="Pull images on every host before deploying"
              checked={form.prePull}
              onChange={(e) => set({ prePull: e.currentTarget.checked })}
            />
            <Switch
              label="Remove containers of services no longer in the file"
              checked={form.removeOrphans}
              onChange={(e) => set({ removeOrphans: e.currentTarget.checked })}
            />
            {start.isError && (
              <Alert color="red" title="Cannot deploy">
                {start.error.message}
              </Alert>
            )}
            <Group justify="flex-end">
              <Button variant="default" onClick={close}>
                Cancel
              </Button>
              <Button
                type="submit"
                loading={start.isPending}
                disabled={!form.stack.trim() || !form.compose.trim()}
              >
                Deploy
              </Button>
            </Group>
          </Stack>
        </form>
      )}
    </Modal>
  );
}

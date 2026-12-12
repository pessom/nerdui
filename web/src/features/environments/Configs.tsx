// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Button,
  Code,
  Group,
  Loader,
  Modal,
  NumberInput,
  Paper,
  Select,
  Stack,
  Table,
  Text,
  TextInput,
  Textarea,
  Tooltip,
} from "@mantine/core";
import { IconPencil, IconPlus, IconSend, IconTrash, IconX } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import {
  configsQuery,
  environmentGroupsQuery,
  keys,
  type Config,
  type ConfigFile,
} from "../../api/queries";
import { useJobsPanel } from "../jobs/JobsContext";

/** A file being edited: text, or binary content kept as it is. */
type EditedFile = { path: string; text: string; binary?: string; mode: string };

function decode(base64: string): { text: string } | { binary: string } {
  const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
  try {
    return { text: new TextDecoder("utf-8", { fatal: true }).decode(bytes) };
  } catch {
    return { binary: base64 };
  }
}

function encode(text: string): string {
  let bin = "";
  for (const b of new TextEncoder().encode(text)) bin += String.fromCharCode(b);
  return btoa(bin);
}

function size(n: number): string {
  return n < 1024 ? `${n} B` : `${(n / 1024).toFixed(1)} KiB`;
}

/** Configs: sets of files delivered to the hosts of a group (#106, ADR-0072). */
export function Configs({ write }: { write: boolean }) {
  const list = useQuery(configsQuery);
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState<Config | "new">();
  const [delivering, setDelivering] = useState<Config>();
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.configs });
  const remove = useMutation({
    mutationFn: (c: Config) =>
      unwrapEmpty(api.DELETE("/api/v1/configs/{id}", { params: { path: { id: c.id } } })),
    onSuccess: () => void refresh(),
  });
  return (
    <Stack>
      <Group justify="space-between">
        <Text size="sm" c="dimmed">
          Files the hosts of a group get in <Code>&lt;data-dir&gt;/configs/&lt;name&gt;/</Code>{" "}
          (e.g. <Code>/var/lib/nerdui/configs/nginx</Code>), for stacks to mount.
        </Text>
        {write && (
          <Button
            leftSection={<IconPlus size={16} />}
            variant="light"
            onClick={() => setEditing("new")}
          >
            Add config
          </Button>
        )}
      </Group>
      {list.isPending && <Loader aria-label="Loading configs" />}
      {list.isError && (
        <Alert color="red" title="Cannot list configs">
          {list.error.message}
        </Alert>
      )}
      {remove.isError && (
        <Alert color="red" title="Cannot remove">
          {remove.error.message}
        </Alert>
      )}
      {list.data?.length === 0 && (
        <Text size="sm" c="dimmed">
          No configs yet.
        </Text>
      )}
      {list.data && list.data.length > 0 && (
        <Table striped verticalSpacing="xs" aria-label="Configs">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Name</Table.Th>
              <Table.Th>Files</Table.Th>
              <Table.Th w={110} />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {list.data.map((c) => (
              <Table.Tr key={c.id}>
                <Table.Td>
                  <Text size="sm" fw={500}>
                    {c.name}
                  </Text>
                  {c.description && (
                    <Text size="xs" c="dimmed">
                      {c.description}
                    </Text>
                  )}
                </Table.Td>
                <Table.Td>
                  <Text size="sm">
                    {c.files.map((f) => f.path).join(", ")} (
                    {size(c.files.reduce((n, f) => n + f.size, 0))})
                  </Text>
                </Table.Td>
                <Table.Td>
                  {write && (
                    <Group gap={4} wrap="nowrap" justify="flex-end">
                      <Tooltip label="Deliver to a group">
                        <ActionIcon
                          variant="subtle"
                          aria-label={`Deliver ${c.name}`}
                          onClick={() => setDelivering(c)}
                        >
                          <IconSend size={16} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Edit">
                        <ActionIcon
                          variant="subtle"
                          color="gray"
                          aria-label={`Edit config ${c.name}`}
                          onClick={() => setEditing(c)}
                        >
                          <IconPencil size={16} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Remove from the server">
                        <ActionIcon
                          variant="subtle"
                          color="red"
                          aria-label={`Remove config ${c.name}`}
                          onClick={() => {
                            if (window.confirm(`Remove config ${c.name}? Hosts keep its files.`))
                              remove.mutate(c);
                          }}
                        >
                          <IconTrash size={16} />
                        </ActionIcon>
                      </Tooltip>
                    </Group>
                  )}
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
      <ConfigDialog
        value={editing}
        onClose={() => setEditing(undefined)}
        onSaved={() => void refresh()}
      />
      <DeliverDialog config={delivering} onClose={() => setDelivering(undefined)} />
    </Stack>
  );
}

const newFile = (): EditedFile => ({ path: "", text: "", mode: "644" });

function ConfigDialog({
  value,
  onClose,
  onSaved,
}: {
  value?: Config | "new";
  onClose: () => void;
  onSaved: () => void;
}) {
  const config = value === "new" ? undefined : value;
  const detail = useQuery({
    queryKey: [...keys.configs, config?.id],
    queryFn: () =>
      unwrap(api.GET("/api/v1/configs/{id}", { params: { path: { id: config?.id ?? 0 } } })),
    enabled: !!config,
  });
  const [form, setForm] = useState<{ name: string; description: string; files: EditedFile[] }>();
  const [loadedFor, setLoadedFor] = useState<string>();
  const key = value === undefined ? undefined : config ? `${config.id}` : "+";
  const ready = !config || detail.data;
  if (key !== loadedFor && ready) {
    setLoadedFor(key);
    setForm({
      name: config?.name ?? "",
      description: config?.description ?? "",
      files: detail.data
        ? detail.data.content.map((f) => ({
            path: f.path,
            mode: (f.mode ?? 0o644).toString(8),
            ...{ text: "", ...decode(f.content) },
          }))
        : [newFile()],
    });
  }
  const save = useMutation({
    mutationFn: () => {
      if (!form) throw new Error("not loaded");
      const files: ConfigFile[] = form.files.map((f) => ({
        path: f.path.trim(),
        content: f.binary ?? encode(f.text),
        mode: parseInt(f.mode || "644", 8),
      }));
      const body = { name: form.name.trim(), description: form.description, files };
      return config
        ? unwrap(api.PUT("/api/v1/configs/{id}", { params: { path: { id: config.id } }, body }))
        : unwrap(api.POST("/api/v1/configs", { body }));
    },
    onSuccess: () => {
      onSaved();
      close();
    },
  });
  const close = () => {
    setLoadedFor(undefined);
    setForm(undefined);
    save.reset();
    onClose();
  };
  const setFile = (i: number, patch: Partial<EditedFile>) =>
    form &&
    setForm({ ...form, files: form.files.map((f, j) => (j === i ? { ...f, ...patch } : f)) });
  return (
    <Modal
      opened={value !== undefined}
      onClose={close}
      title={config ? `Edit config ${config.name}` : "Add config"}
      size="xl"
    >
      {!form && <Loader aria-label="Loading" />}
      {form && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            save.mutate();
          }}
        >
          <Stack>
            <Group grow align="flex-start">
              <TextInput
                label="Name"
                description="Its directory on the hosts"
                required
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.currentTarget.value })}
              />
              <TextInput
                label="Description"
                value={form.description}
                onChange={(e) => setForm({ ...form, description: e.currentTarget.value })}
              />
            </Group>
            {form.files.map((f, i) => (
              <Paper key={i} withBorder p="sm">
                <Stack gap="xs">
                  <Group align="flex-end" wrap="nowrap">
                    <TextInput
                      style={{ flex: 1 }}
                      label="Path"
                      placeholder="conf.d/site.conf"
                      required
                      value={f.path}
                      onChange={(e) => setFile(i, { path: e.currentTarget.value })}
                    />
                    <TextInput
                      w={90}
                      label="Mode"
                      ff="monospace"
                      value={f.mode}
                      onChange={(e) => setFile(i, { mode: e.currentTarget.value })}
                    />
                    <ActionIcon
                      variant="subtle"
                      color="red"
                      mb={4}
                      aria-label={`Remove file ${f.path || i + 1}`}
                      disabled={form.files.length === 1}
                      onClick={() =>
                        setForm({ ...form, files: form.files.filter((_, j) => j !== i) })
                      }
                    >
                      <IconX size={16} />
                    </ActionIcon>
                  </Group>
                  {f.binary ? (
                    <Text size="sm" c="dimmed">
                      Binary file, kept as it is.
                    </Text>
                  ) : (
                    <Textarea
                      aria-label={`Content of ${f.path || `file ${i + 1}`}`}
                      autosize
                      minRows={3}
                      maxRows={14}
                      styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
                      value={f.text}
                      onChange={(e) => setFile(i, { text: e.currentTarget.value })}
                    />
                  )}
                </Stack>
              </Paper>
            ))}
            <Button
              variant="subtle"
              leftSection={<IconPlus size={16} />}
              onClick={() => setForm({ ...form, files: [...form.files, newFile()] })}
            >
              Add file
            </Button>
            {save.isError && (
              <Alert color="red" title="Cannot save">
                {save.error.message}
              </Alert>
            )}
            <Group justify="flex-end">
              <Button variant="default" onClick={close}>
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

function DeliverDialog({ config, onClose }: { config?: Config; onClose: () => void }) {
  const groups = useQuery({ ...environmentGroupsQuery, enabled: !!config });
  const panel = useJobsPanel();
  const queryClient = useQueryClient();
  const [group, setGroup] = useState<string | null>(null);
  const [parallel, setParallel] = useState(5);
  const deliver = useMutation({
    mutationFn: (c: Config) =>
      unwrap(
        api.POST("/api/v1/configs/{id}/deliver", {
          params: { path: { id: c.id } },
          body: { group: Number(group), parallel },
        }),
      ),
    onSuccess: async ({ job }) => {
      await queryClient.invalidateQueries({ queryKey: keys.jobs });
      close();
      panel.open(job.id);
    },
  });
  const close = () => {
    setGroup(null);
    deliver.reset();
    onClose();
  };
  return (
    <Modal opened={!!config} onClose={close} title={config ? `Deliver ${config.name}` : ""}>
      {config && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            deliver.mutate(config);
          }}
        >
          <Stack>
            <Text size="sm">
              Writes the files into <Code>{`<data-dir>/configs/${config.name}/`}</Code> on every
              host of the group. Files are rewritten in place: running containers see the new
              content; restart them if the program reads it only at start.
            </Text>
            <Select
              label="Group"
              required
              data={(groups.data ?? []).map((g) => ({
                value: String(g.id),
                label: `${g.name} (${g.members.length})`,
              }))}
              value={group}
              onChange={setGroup}
            />
            <NumberInput
              label="Hosts at once"
              min={1}
              max={10}
              value={parallel}
              onChange={(v) => setParallel(typeof v === "number" ? v : 5)}
            />
            {deliver.isError && (
              <Alert color="red" title="Cannot deliver">
                {deliver.error.message}
              </Alert>
            )}
            <Group justify="flex-end">
              <Button variant="default" onClick={close}>
                Cancel
              </Button>
              <Button type="submit" loading={deliver.isPending} disabled={!group}>
                Deliver
              </Button>
            </Group>
          </Stack>
        </form>
      )}
    </Modal>
  );
}

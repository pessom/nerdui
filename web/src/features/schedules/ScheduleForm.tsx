// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Button,
  Checkbox,
  Group,
  Modal,
  NumberInput,
  PasswordInput,
  SegmentedControl,
  Select,
  SimpleGrid,
  Stack,
  Switch,
  Text,
  TextInput,
  Textarea,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, unwrap } from "../../api/client";
import { environmentsQuery, gitCredentialsQuery } from "../../api/queries";
import { defaultEnvironment } from "../environments/agent";
import { proceduresQuery } from "../procedures/queries";
import { backupTargetsQuery } from "../volumes/backups";
import {
  describeCron,
  kindLabels,
  needsEnvironment,
  scheduleQuery,
  needsNamespace,
  targetKinds,
  type Schedule,
  type ScheduleInput,
  type ScheduleKind,
  schedulesKey,
} from "./kinds";

const cronExamples = [
  { value: "0 3 * * *", label: "Every day at 03:00" },
  { value: "0 */6 * * *", label: "Every 6 hours" },
  { value: "0 4 * * 0", label: "Sundays at 04:00" },
  { value: "*/15 * * * *", label: "Every 15 minutes" },
];

function initial(s?: Schedule): ScheduleInput {
  return s
    ? {
        name: s.name,
        kind: s.kind,
        environment: s.environment ?? "",
        namespace: s.namespace ?? "",
        target: s.target ?? "",
        options: { ...s.options },
        password: "",
        cron: s.cron,
        enabled: s.enabled,
      }
    : {
        name: "",
        kind: "prune",
        environment: "local",
        namespace: "default",
        target: "",
        options: { images: true },
        password: "",
        cron: "0 3 * * *",
        enabled: true,
      };
}

/** Creates or edits a schedule (#82). */
export function ScheduleForm({
  schedule,
  opened,
  onClose,
}: {
  schedule?: Schedule;
  opened: boolean;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const envs = useQuery(environmentsQuery);
  const [form, setForm] = useState<ScheduleInput>(() => initial(schedule));
  // A new schedule starts in the default environment once they are known: a server may have
  // no local one (ADR-0062).
  const fallback = defaultEnvironment(envs.data);
  if (!schedule && fallback && !envs.data?.some((e) => e.id === form.environment)) {
    setForm((f) => ({ ...f, environment: fallback }));
  }
  const targets = useQuery({
    ...backupTargetsQuery(form.environment || "local"),
    enabled: opened && form.kind === "volume.backup",
  });
  const credentials = useQuery({
    ...gitCredentialsQuery(""),
    enabled: opened && form.kind === "stacks.git-backup",
  });
  // Backups of nerdui go to the server's own targets (#109).
  const serverTargets = useQuery({
    ...backupTargetsQuery(""),
    enabled: opened && form.kind === "backup",
  });
  const procedures = useQuery({
    ...proceduresQuery,
    enabled: opened && form.kind === "procedure.run",
  });
  const set = (patch: Partial<ScheduleInput>) => setForm((f) => ({ ...f, ...patch }));
  const setOption = (patch: Partial<NonNullable<ScheduleInput["options"]>>) =>
    setForm((f) => ({ ...f, options: { ...f.options, ...patch } }));
  // A schedule stays where it was created: the server, or a remote environment's agent.
  const save = useMutation({
    mutationFn: () => {
      const body = needsEnvironment(form.kind) ? form : { ...form, environment: "" };
      return schedule
        ? unwrap(
            api.PUT("/api/v1/schedules/{id}", {
              params: { path: { id: schedule.id }, query: scheduleQuery(schedule) },
              body,
            }),
          )
        : unwrap(api.POST("/api/v1/schedules", { params: { query: scheduleQuery(body) }, body }));
    },
    onSuccess: (s) => {
      void queryClient.invalidateQueries({ queryKey: schedulesKey });
      notifications.show({ color: "teal", message: `Schedule ${s.name} saved` });
      onClose();
    },
  });
  const kind = form.kind;
  const o = form.options ?? {};
  const cronText = describeCron(form.cron);
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  return (
    <Modal
      opened={opened}
      onClose={onClose}
      size="lg"
      title={schedule ? `Edit ${schedule.name}` : "New schedule"}
    >
      <form onSubmit={onSubmit}>
        <Stack>
          {save.error && <Alert color="red">{save.error.message}</Alert>}
          <TextInput
            label="Name"
            required
            value={form.name}
            onChange={(e) => set({ name: e.currentTarget.value })}
          />
          <Select
            label="Task"
            data={Object.entries(kindLabels).map(([value, label]) => ({ value, label }))}
            value={kind}
            onChange={(v) => v && set({ kind: v as ScheduleKind })}
            allowDeselect={false}
          />
          {needsEnvironment(kind) && (
            <SimpleGrid cols={needsNamespace(kind) ? 2 : 1}>
              <Select
                label="Environment"
                data={(envs.data ?? []).map((e) => ({ value: e.id, label: e.name }))}
                value={form.environment}
                onChange={(v) =>
                  v && set({ environment: v, options: { ...o, targetId: undefined } })
                }
                allowDeselect={false}
                disabled={!!schedule}
                description={schedule ? "Kept where the schedule was created" : undefined}
              />
              {needsNamespace(kind) && (
                <TextInput
                  label="Namespace"
                  required
                  value={form.namespace}
                  onChange={(e) => set({ namespace: e.currentTarget.value })}
                />
              )}
            </SimpleGrid>
          )}
          {targetKinds.includes(kind) && (
            <TextInput
              label={kind.startsWith("stack") ? "Stack" : "Container name"}
              required
              value={form.target}
              onChange={(e) => set({ target: e.currentTarget.value })}
            />
          )}
          {kind === "procedure.run" && (
            <Select
              label="Procedure"
              description="Runs as the user who saved the procedure last, with their permissions"
              required
              searchable
              data={(procedures.data ?? []).map((p) => ({ value: String(p.id), label: p.name }))}
              value={form.target || null}
              onChange={(v) => set({ target: v ?? "" })}
            />
          )}
          {kind === "stacks.git-backup" && (
            <>
              <Text size="sm" c="dimmed">
                Commits the configuration of the stacks of every reachable environment — compose
                files, Git sources, non-secret variables, names of secrets and .env keys — to
                &lt;directory&gt;/&lt;environment&gt;/stacks/ of the repository. Secret values are
                never written.
              </Text>
              <TextInput
                label="Repository"
                placeholder="https://git.example.com/ops/nerdui-config.git"
                required
                value={o.repoUrl ?? ""}
                onChange={(e) => setOption({ repoUrl: e.currentTarget.value })}
              />
              <SimpleGrid cols={3}>
                <TextInput
                  label="Branch"
                  placeholder="main"
                  value={o.repoBranch ?? ""}
                  onChange={(e) => setOption({ repoBranch: e.currentTarget.value })}
                />
                <TextInput
                  label="Directory"
                  placeholder="(root)"
                  value={o.repoPath ?? ""}
                  onChange={(e) => setOption({ repoPath: e.currentTarget.value })}
                />
                <Select
                  label="Credential"
                  placeholder="None"
                  clearable
                  data={(credentials.data?.credentials ?? []).map((c) => ({
                    value: String(c.id),
                    label: c.name,
                  }))}
                  value={o.credentialId ? String(o.credentialId) : null}
                  onChange={(v) => setOption({ credentialId: v ? Number(v) : undefined })}
                />
              </SimpleGrid>
            </>
          )}
          {kind === "host.script" && (
            <>
              <Textarea
                label="Script"
                description="Runs with /bin/sh -c as root on the host. Needs nerdui on that host started with --enable-host-shell, and the host:exec permission."
                required
                autosize
                minRows={4}
                maxRows={16}
                styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
                value={form.target}
                onChange={(e) => set({ target: e.currentTarget.value })}
              />
              <NumberInput
                label="Timeout"
                description="Seconds; the script is stopped after it"
                min={1}
                max={86400}
                placeholder="3600"
                value={o.timeout ?? ""}
                onChange={(v) => setOption({ timeout: v === "" ? undefined : Number(v) })}
              />
            </>
          )}
          {kind === "prune" && (
            <Stack gap={6}>
              <Text size="sm" fw={500}>
                Remove
              </Text>
              <Checkbox
                label="Stopped containers"
                checked={!!o.containers}
                onChange={(e) => setOption({ containers: e.currentTarget.checked })}
              />
              <Checkbox
                label="Dangling images"
                checked={!!o.images}
                onChange={(e) => setOption({ images: e.currentTarget.checked })}
              />
              <Checkbox
                ml="lg"
                label="All images unused by containers"
                disabled={!o.images}
                checked={!!o.allImages}
                onChange={(e) => setOption({ allImages: e.currentTarget.checked })}
              />
              <Checkbox
                label="Unused networks"
                checked={!!o.networks}
                onChange={(e) => setOption({ networks: e.currentTarget.checked })}
              />
              <Checkbox
                label="Build cache"
                checked={!!o.buildCache}
                onChange={(e) => setOption({ buildCache: e.currentTarget.checked })}
              />
            </Stack>
          )}
          {kind === "volume.backup" && (
            <>
              <TextInput
                label="Volume"
                required
                value={form.target}
                onChange={(e) => set({ target: e.currentTarget.value })}
              />
              <SimpleGrid cols={2}>
                <Select
                  label="Backup target"
                  required
                  placeholder={
                    targets.data?.targets.length === 0 ? "Add one under Settings" : undefined
                  }
                  data={(targets.data?.targets ?? []).map((t) => ({
                    value: String(t.id),
                    label: t.name,
                  }))}
                  value={o.targetId ? String(o.targetId) : null}
                  onChange={(v) => setOption({ targetId: v ? Number(v) : undefined })}
                />
                <NumberInput
                  label="Keep"
                  description="Newest archives kept"
                  min={1}
                  max={1000}
                  placeholder="7"
                  value={o.keep ?? ""}
                  onChange={(v) => setOption({ keep: v === "" ? undefined : Number(v) })}
                />
              </SimpleGrid>
              <Checkbox
                label="Stop containers using the volume meanwhile"
                checked={!!o.stopContainers}
                onChange={(e) => setOption({ stopContainers: e.currentTarget.checked })}
              />
            </>
          )}
          {kind === "backup" && (
            <>
              <Stack gap={4}>
                <Text size="sm" fw={500}>
                  Store in
                </Text>
                <SegmentedControl
                  aria-label="Store in"
                  value={o.targetId ? "target" : "directory"}
                  onChange={(v) =>
                    setOption(
                      v === "target"
                        ? {
                            targetId: serverTargets.data?.targets[0]?.id ?? -1,
                            directory: undefined,
                          }
                        : { targetId: undefined },
                    )
                  }
                  data={[
                    { value: "directory", label: "A directory on the host" },
                    { value: "target", label: "A backup target (S3…)" },
                  ]}
                />
              </Stack>
              <SimpleGrid cols={2}>
                {o.targetId ? (
                  <Select
                    label="Backup target"
                    description="Archives go to nerdui-backups/ in it"
                    required
                    placeholder={
                      serverTargets.data?.targets.length === 0
                        ? "Add one under Settings"
                        : undefined
                    }
                    data={(serverTargets.data?.targets ?? []).map((t) => ({
                      value: String(t.id),
                      label: t.name,
                    }))}
                    value={o.targetId > 0 ? String(o.targetId) : null}
                    onChange={(v) => setOption({ targetId: v ? Number(v) : -1 })}
                  />
                ) : (
                  <TextInput
                    label="Directory on the host"
                    placeholder="<data-dir>/backups"
                    value={o.directory ?? ""}
                    onChange={(e) => setOption({ directory: e.currentTarget.value })}
                  />
                )}
                <NumberInput
                  label="Keep"
                  description="Newest archives kept"
                  min={1}
                  max={1000}
                  placeholder="7"
                  value={o.keep ?? ""}
                  onChange={(v) => setOption({ keep: v === "" ? undefined : Number(v) })}
                />
              </SimpleGrid>
              <PasswordInput
                label="Backup password"
                description={
                  schedule?.hasPassword
                    ? "Leave empty to keep the stored password"
                    : "At least 12 characters; needed to restore"
                }
                required={!schedule?.hasPassword}
                autoComplete="new-password"
                value={form.password}
                onChange={(e) => set({ password: e.currentTarget.value })}
              />
            </>
          )}
          <Group align="flex-end" grow>
            <TextInput
              label="Cron"
              description={cronText ?? "Minute, hour, day, month, weekday; or @daily, @every 6h"}
              error={form.cron.trim() && !cronText ? "Not a valid cron expression" : undefined}
              ff="monospace"
              required
              value={form.cron}
              onChange={(e) => set({ cron: e.currentTarget.value })}
            />
            <Select
              label="Examples"
              placeholder="Pick one"
              data={cronExamples}
              value={null}
              onChange={(v) => v && set({ cron: v })}
            />
          </Group>
          <Text size="xs" c="dimmed">
            Times are in the server&apos;s time zone. A run missed while nerdui was stopped runs
            once after it starts.
          </Text>
          <Switch
            label="Enabled"
            checked={form.enabled}
            onChange={(e) => set({ enabled: e.currentTarget.checked })}
          />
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
    </Modal>
  );
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Button,
  Group,
  List,
  Modal,
  NumberInput,
  SegmentedControl,
  Stack,
  Text,
  TextInput,
  Textarea,
} from "@mantine/core";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap } from "../../api/client";
import { keys, type EnvironmentGroup } from "../../api/queries";
import { useJobsPanel } from "../jobs/JobsContext";
import { describeCron, schedulesKey } from "../schedules/kinds";

type Mode = "now" | "schedule";

type Form = {
  mode: Mode;
  script: string;
  timeout: number | "";
  parallel: number;
  name: string;
  cron: string;
};

const empty: Form = {
  mode: "now",
  script: "",
  timeout: "",
  parallel: 10,
  name: "",
  cron: "0 3 * * *",
};

type Result = { environment: string; error?: string };

/** Runs a script on every host of a group now, or schedules it on each host (#105, ADR-0071). */
export function GroupScriptDialog({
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
  const [form, setForm] = useState<Form>(empty);
  const [results, setResults] = useState<Result[]>();
  const set = (patch: Partial<Form>) => setForm({ ...form, ...patch });
  const timeout = form.timeout === "" ? 0 : form.timeout;
  const run = useMutation({
    mutationFn: async (g: EnvironmentGroup) => {
      if (form.mode === "now") {
        const { job } = await unwrap(
          api.POST("/api/v1/environment-groups/{id}/script", {
            params: { path: { id: g.id } },
            body: { script: form.script, timeout, parallel: form.parallel },
          }),
        );
        return { job: job.id };
      }
      const { results } = await unwrap(
        api.POST("/api/v1/environment-groups/{id}/schedules", {
          params: { path: { id: g.id } },
          body: {
            name: form.name,
            kind: "host.script",
            target: form.script,
            options: { timeout },
            cron: form.cron,
            enabled: true,
          },
        }),
      );
      return { results };
    },
    onSuccess: async (r) => {
      if (r.job) {
        await queryClient.invalidateQueries({ queryKey: keys.jobs });
        close();
        panel.open(r.job);
        return;
      }
      void queryClient.invalidateQueries({ queryKey: schedulesKey });
      setResults(r.results);
    },
  });
  const close = () => {
    setForm(empty);
    setResults(undefined);
    run.reset();
    onClose();
  };
  const cronText = describeCron(form.cron);
  const name = (env: string) => names.get(env) ?? env;
  return (
    <Modal
      opened={!!group}
      onClose={close}
      title={group ? `Run a script on ${group.name}` : ""}
      size="xl"
    >
      {group && results && (
        <Stack>
          <Text size="sm">Schedule {form.name}:</Text>
          <List size="sm" spacing={4}>
            {results.map((r) => (
              <List.Item key={r.environment}>
                {name(r.environment)}:{" "}
                {r.error ? (
                  <Text span c="red" size="sm">
                    {r.error}
                  </Text>
                ) : (
                  "created"
                )}
              </List.Item>
            ))}
          </List>
          <Group justify="flex-end">
            <Button onClick={close}>Done</Button>
          </Group>
        </Stack>
      )}
      {group && !results && (
        <form
          onSubmit={(ev) => {
            ev.preventDefault();
            run.mutate(group);
          }}
        >
          <Stack>
            <Text size="sm">
              On {group.members.map(name).join(", ")}, as root with /bin/sh -c. Hosts need nerdui
              started with --enable-host-shell.
            </Text>
            <SegmentedControl
              aria-label="When"
              value={form.mode}
              onChange={(v) => set({ mode: v as Mode })}
              data={[
                { value: "now", label: "Run now" },
                { value: "schedule", label: "On a schedule on each host" },
              ]}
            />
            <Textarea
              label="Script"
              required
              autosize
              minRows={4}
              maxRows={16}
              styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
              value={form.script}
              onChange={(e) => set({ script: e.currentTarget.value })}
            />
            <Group grow align="flex-start">
              <NumberInput
                label="Timeout"
                description="Seconds per host"
                min={1}
                max={86400}
                placeholder="3600"
                value={form.timeout}
                onChange={(v) => set({ timeout: typeof v === "number" ? v : "" })}
              />
              {form.mode === "now" ? (
                <NumberInput
                  label="Hosts at once"
                  min={1}
                  max={10}
                  value={form.parallel}
                  onChange={(v) => set({ parallel: typeof v === "number" ? v : 10 })}
                />
              ) : (
                <TextInput
                  label="Cron"
                  description={cronText ?? "Minute, hour, day, month, weekday"}
                  error={form.cron.trim() && !cronText ? "Not a valid cron expression" : undefined}
                  ff="monospace"
                  required
                  value={form.cron}
                  onChange={(e) => set({ cron: e.currentTarget.value })}
                />
              )}
            </Group>
            {form.mode === "schedule" && (
              <TextInput
                label="Schedule name"
                description="The schedule is created on each host and runs there, also while the server is unreachable."
                required
                value={form.name}
                onChange={(e) => set({ name: e.currentTarget.value })}
              />
            )}
            {run.isError && (
              <Alert color="red" title="Cannot run">
                {run.error.message}
              </Alert>
            )}
            <Group justify="flex-end">
              <Button variant="default" onClick={close}>
                Cancel
              </Button>
              <Button
                type="submit"
                loading={run.isPending}
                disabled={!form.script.trim() || (form.mode === "schedule" && !form.name.trim())}
              >
                {form.mode === "now" ? "Run" : "Create schedules"}
              </Button>
            </Group>
          </Stack>
        </form>
      )}
    </Modal>
  );
}

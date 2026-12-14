// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Badge,
  Button,
  Checkbox,
  Code,
  Group,
  List,
  Paper,
  Select,
  SimpleGrid,
  Stack,
  Table,
  Text,
  TextInput,
  Title,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap } from "../../api/client";
import { gitCredentialsQuery, keys } from "../../api/queries";
import type { components } from "../../api/schema";
import { Time } from "../../components/Time";
import { useJobsPanel } from "../jobs/JobsContext";

type Settings = components["schemas"]["GitOpsSettings"];
type Plan = components["schemas"]["GitOpsPlan"];

const gitopsKey = ["gitops"] as const;

const intervals = [
  { value: "0", label: "Only when I check" },
  { value: "300", label: "Every 5 minutes" },
  { value: "900", label: "Every 15 minutes" },
  { value: "3600", label: "Every hour" },
  { value: "21600", label: "Every 6 hours" },
  { value: "86400", label: "Every day" },
];

const actionColor: Record<string, string> = {
  create: "teal",
  update: "blue",
  extra: "gray",
  conflict: "red",
};

/**
 * Stacks as code (#40, ADR-0076): a repository in the layout of the Git backups (ADR-0075)
 * describes the stacks; nerdui shows how the hosts differ and applies it on request.
 */
export function GitOpsSettingsCard({
  write,
  check,
  apply,
}: {
  /** settings:write */
  write: boolean;
  /** stacks:read */
  check: boolean;
  /** stacks:write and stacks:deploy */
  apply: boolean;
}) {
  const queryClient = useQueryClient();
  const panel = useJobsPanel();
  const state = useQuery({
    queryKey: gitopsKey,
    queryFn: () => unwrap(api.GET("/api/v1/gitops")),
  });
  const credentials = useQuery(gitCredentialsQuery(""));
  const [form, setForm] = useState<Settings>();
  const [loaded, setLoaded] = useState(false);
  if (!loaded && state.data) {
    setLoaded(true);
    setForm(state.data.settings);
  }
  const [deploy, setDeploy] = useState(true);
  const [removeExtra, setRemoveExtra] = useState(false);
  const save = useMutation({
    mutationFn: (s: Settings) => unwrap(api.PUT("/api/v1/gitops", { body: s })),
    onSuccess: (r) => {
      setForm(r.settings);
      void queryClient.invalidateQueries({ queryKey: gitopsKey });
      notifications.show({ color: "teal", message: "Repository saved" });
    },
  });
  const runCheck = useMutation({
    mutationFn: () => unwrap(api.POST("/api/v1/gitops/check")),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: gitopsKey }),
  });
  const runApply = useMutation({
    mutationFn: (commit: string) =>
      unwrap(api.POST("/api/v1/gitops/apply", { body: { commit, deploy, removeExtra } })),
    onSuccess: async ({ job }) => {
      await queryClient.invalidateQueries({ queryKey: keys.jobs });
      panel.open(job.id);
    },
  });
  const plan: Plan | undefined = runCheck.data ?? state.data?.plan;
  const set = (patch: Partial<Settings>) => form && setForm({ ...form, ...patch });
  const configured = !!state.data?.settings.repoUrl;
  return (
    <Paper withBorder p="md" component="section" aria-label="Stacks as code">
      <Stack>
        <Title order={4}>Stacks as code</Title>
        <Text size="sm" c="dimmed">
          A Git repository describes the stacks of each environment, in the layout of the{" "}
          <em>Back up stacks to Git</em> schedule:{" "}
          <Code>&lt;directory&gt;/&lt;environment&gt;/stacks/&lt;stack&gt;/</Code> with the compose
          file and <Code>stack.yaml</Code>. nerdui shows how the hosts differ; you apply the
          changes.
        </Text>
        {state.isError && <Alert color="red">{state.error.message}</Alert>}
        {form && (
          <form
            onSubmit={(ev) => {
              ev.preventDefault();
              save.mutate(form);
            }}
          >
            <Stack gap="xs">
              <TextInput
                label="Repository"
                placeholder="https://git.example.com/ops/stacks.git (empty: off)"
                disabled={!write}
                value={form.repoUrl}
                onChange={(e) => set({ repoUrl: e.currentTarget.value })}
              />
              <SimpleGrid cols={{ base: 1, sm: 4 }}>
                <TextInput
                  label="Branch"
                  placeholder="main"
                  disabled={!write}
                  value={form.branch}
                  onChange={(e) => set({ branch: e.currentTarget.value })}
                />
                <TextInput
                  label="Directory"
                  placeholder="(root)"
                  disabled={!write}
                  value={form.path}
                  onChange={(e) => set({ path: e.currentTarget.value })}
                />
                <Select
                  label="Credential"
                  placeholder="None"
                  clearable
                  disabled={!write}
                  data={(credentials.data?.credentials ?? []).map((c) => ({
                    value: String(c.id),
                    label: c.name,
                  }))}
                  value={form.credentialId ? String(form.credentialId) : null}
                  onChange={(v) => set({ credentialId: v ? Number(v) : 0 })}
                />
                <Select
                  label="Compare"
                  disabled={!write}
                  allowDeselect={false}
                  data={intervals}
                  value={String(form.pollInterval)}
                  onChange={(v) =>
                    v && set({ pollInterval: Number(v) as Settings["pollInterval"] })
                  }
                />
              </SimpleGrid>
              {save.isError && <Alert color="red">{save.error.message}</Alert>}
              {write && (
                <Group justify="flex-end">
                  <Button type="submit" variant="default" loading={save.isPending}>
                    Save
                  </Button>
                </Group>
              )}
            </Stack>
          </form>
        )}
        {configured && check && (
          <Group>
            <Button variant="light" loading={runCheck.isPending} onClick={() => runCheck.mutate()}>
              Compare now
            </Button>
            {plan?.checkedAt && (
              <Text size="xs" c="dimmed">
                Compared <Time value={plan.checkedAt} />
                {plan.commit.hash && ` with ${plan.commit.hash.slice(0, 7)} ${plan.commit.message}`}
              </Text>
            )}
          </Group>
        )}
        {runCheck.isError && <Alert color="red">{runCheck.error.message}</Alert>}
        {plan?.error && <Alert color="red">{plan.error}</Alert>}
        {plan && !plan.error && <PlanView plan={plan} />}
        {plan && !plan.error && apply && plan.changes.length > 0 && (
          <Stack gap="xs">
            <Checkbox
              label="Deploy changed stacks where they run, and new ones in the default namespace"
              checked={deploy}
              onChange={(e) => setDeploy(e.currentTarget.checked)}
            />
            <Checkbox
              label="Remove stacks the repository does not have"
              checked={removeExtra}
              onChange={(e) => setRemoveExtra(e.currentTarget.checked)}
            />
            {runApply.isError && <Alert color="red">{runApply.error.message}</Alert>}
            <Group justify="flex-end">
              <Button
                loading={runApply.isPending}
                onClick={() => runApply.mutate(plan.commit.hash)}
              >
                Apply {plan.commit.hash.slice(0, 7)}
              </Button>
            </Group>
          </Stack>
        )}
      </Stack>
    </Paper>
  );
}

function PlanView({ plan }: { plan: Plan }) {
  return (
    <Stack gap="xs">
      {plan.changes.length === 0 ? (
        <Text size="sm">The hosts match the repository.</Text>
      ) : (
        <Table striped verticalSpacing={4} aria-label="Differences">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Environment</Table.Th>
              <Table.Th>Stack</Table.Th>
              <Table.Th>Change</Table.Th>
              <Table.Th>Details</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {plan.changes.map((c) => (
              <Table.Tr key={`${c.environment}/${c.stack}`}>
                <Table.Td>{c.environment}</Table.Td>
                <Table.Td>{c.stack}</Table.Td>
                <Table.Td>
                  <Badge variant="light" color={actionColor[c.action] ?? "gray"}>
                    {c.action}
                  </Badge>
                </Table.Td>
                <Table.Td>
                  <List size="xs">
                    {c.details.map((d) => (
                      <List.Item key={d}>{d}</List.Item>
                    ))}
                    {c.missingSecrets && c.missingSecrets.length > 0 && (
                      <List.Item>set secrets on the host: {c.missingSecrets.join(", ")}</List.Item>
                    )}
                  </List>
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
      {plan.unavailable.length > 0 && (
        <Text size="xs" c="dimmed">
          Not compared (offline): {plan.unavailable.join(", ")}
        </Text>
      )}
      {plan.unknown.length > 0 && (
        <Text size="xs" c="dimmed">
          Folders that name no environment: {plan.unknown.join(", ")}
        </Text>
      )}
      {plan.notInRepository.length > 0 && (
        <Text size="xs" c="dimmed">
          Environments the repository does not describe (left alone):{" "}
          {plan.notInRepository.join(", ")}
        </Text>
      )}
    </Stack>
  );
}

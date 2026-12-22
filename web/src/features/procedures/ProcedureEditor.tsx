// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Button,
  Card,
  Checkbox,
  Code,
  Group,
  Loader,
  Modal,
  NumberInput,
  Paper,
  SegmentedControl,
  Select,
  SimpleGrid,
  Stack,
  Switch,
  Text,
  TextInput,
  Textarea,
  Tooltip,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { IconArrowDown, IconArrowUp, IconPlus, IconTrash } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useState, type FormEvent } from "react";
import { api, unwrap } from "../../api/client";
import { environmentGroupsQuery, environmentsQuery } from "../../api/queries";
import {
  proceduresKey,
  type Procedure,
  type ProcedureInput,
  type ProcedureStage,
  type ProcedureStep,
  type StepKind,
} from "./queries";

const kindLabels: Record<StepKind, string> = {
  stack: "Stack",
  container: "Container",
  "image.pull": "Pull an image",
  "image.build": "Build an image",
  "host.script": "Script on the host",
  notify: "Notify",
  script: "Script (JavaScript)",
};

const stackActions = [
  { value: "redeploy", label: "Redeploy (pull images, recreate changed)" },
  { value: "up", label: "Up" },
  { value: "git-pull", label: "Pull from Git and redeploy" },
  { value: "pull", label: "Pull images" },
  { value: "restart", label: "Restart" },
  { value: "start", label: "Start" },
  { value: "stop", label: "Stop" },
  { value: "down", label: "Down" },
];

const containerActions = [
  { value: "restart", label: "Restart" },
  { value: "redeploy", label: "Redeploy (pull the image, recreate)" },
  { value: "start", label: "Start" },
  { value: "stop", label: "Stop" },
];

/** A new step of a kind with its usual defaults. */
function newStep(kind: StepKind, env: string): ProcedureStep {
  switch (kind) {
    case "stack":
      return { kind, environment: env, target: "", action: "redeploy" };
    case "container":
      return { kind, environment: env, target: "", action: "restart" };
    case "image.pull":
      return { kind, environment: env, reference: "" };
    case "image.build":
      return { kind, environment: env, build: { source: "git", url: "", tags: [] } };
    case "host.script":
      return { kind, environment: env, script: "" };
    case "notify":
      return { kind, title: "", severity: "info" };
    case "script":
      return { kind, script: scriptExample };
  }
}

const scriptExample = `// Calls run as the user the procedure runs for. For example:
const { stacks } = nerdui.get("environments/local/stacks");
for (const s of stacks.filter((s) => s.name.startsWith("web"))) {
  nerdui.run("POST", \`environments/local/stacks/\${s.name}/up\`, { pull: true });
  log("redeployed", s.name);
}
`;

const ScriptEditor = lazy(() => import("./ScriptEditor"));

type Build = {
  source?: string;
  url?: string;
  ref?: string;
  context?: string;
  file?: string;
  dockerfile?: string;
  tags?: string[];
  push?: boolean;
};

/** Edits a procedure: stages run one after another, the steps of a stage at the same time. */
export function ProcedureEditor({
  procedure,
  onClose,
}: {
  procedure: Procedure | null;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const envs = useQuery(environmentsQuery);
  const groups = useQuery(environmentGroupsQuery);
  const defaultEnv = envs.data?.[0]?.id ?? "local";
  const [form, setForm] = useState<ProcedureInput>(() =>
    procedure
      ? { name: procedure.name, description: procedure.description, stages: procedure.stages }
      : { name: "", description: "", stages: [{ name: "", steps: [newStep("stack", "local")] }] },
  );
  const setStage = (i: number, patch: Partial<ProcedureStage>) =>
    setForm((f) => ({ ...f, stages: f.stages.map((s, j) => (j === i ? { ...s, ...patch } : s)) }));
  const setStep = (i: number, k: number, patch: Partial<ProcedureStep>) =>
    setForm((f) => ({
      ...f,
      stages: f.stages.map((s, j) =>
        j === i ? { ...s, steps: s.steps.map((st, m) => (m === k ? { ...st, ...patch } : st)) } : s,
      ),
    }));
  const moveStage = (i: number, by: number) =>
    setForm((f) => {
      const stages = [...f.stages];
      const moved = stages.splice(i, 1);
      stages.splice(i + by, 0, ...moved);
      return { ...f, stages };
    });

  const save = useMutation({
    mutationFn: () =>
      procedure
        ? unwrap(
            api.PUT("/api/v1/procedures/{id}", {
              params: { path: { id: procedure.id } },
              body: form,
            }),
          )
        : unwrap(api.POST("/api/v1/procedures", { body: form })),
    onSuccess: (p) => {
      void queryClient.invalidateQueries({ queryKey: proceduresKey });
      notifications.show({ color: "teal", message: `Procedure ${p.name} saved` });
      onClose();
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };

  const envOptions = (envs.data ?? []).map((e) => ({ value: e.id, label: e.name }));
  const groupOptions = (groups.data ?? []).map((g) => ({ value: String(g.id), label: g.name }));

  return (
    <Modal
      opened
      onClose={onClose}
      title={procedure ? `Edit ${procedure.name}` : "New procedure"}
      size="xl"
    >
      <form onSubmit={submit}>
        <Stack gap="sm">
          <TextInput
            label="Name"
            required
            maxLength={100}
            data-autofocus
            value={form.name}
            onChange={(e) => setForm((f) => ({ ...f, name: e.currentTarget.value }))}
          />
          <Textarea
            label="Description"
            autosize
            minRows={1}
            maxLength={1000}
            value={form.description ?? ""}
            onChange={(e) => setForm((f) => ({ ...f, description: e.currentTarget.value }))}
          />
          <Text size="sm" c="dimmed">
            Stages run one after another; the steps of a stage run at the same time. A failed step
            stops the procedure unless it may continue on error. Saving makes you the owner:
            schedules and webhooks run the procedure as you, with your permissions.
          </Text>
          {form.stages.map((stage, i) => (
            <Card key={i} withBorder padding="sm" aria-label={`Stage ${i + 1}`}>
              <Stack gap="xs">
                <Group justify="space-between" wrap="nowrap">
                  <TextInput
                    placeholder={`Stage ${i + 1}`}
                    aria-label={`Name of stage ${i + 1}`}
                    value={stage.name ?? ""}
                    onChange={(e) => setStage(i, { name: e.currentTarget.value })}
                    style={{ flex: 1 }}
                  />
                  <Switch
                    label="Disabled"
                    checked={!!stage.disabled}
                    onChange={(e) => setStage(i, { disabled: e.currentTarget.checked })}
                  />
                  <ActionIcon
                    variant="subtle"
                    color="gray"
                    disabled={i === 0}
                    onClick={() => moveStage(i, -1)}
                    aria-label={`Move stage ${i + 1} up`}
                  >
                    <IconArrowUp size={16} />
                  </ActionIcon>
                  <ActionIcon
                    variant="subtle"
                    color="gray"
                    disabled={i === form.stages.length - 1}
                    onClick={() => moveStage(i, 1)}
                    aria-label={`Move stage ${i + 1} down`}
                  >
                    <IconArrowDown size={16} />
                  </ActionIcon>
                  <Tooltip label="Remove stage">
                    <ActionIcon
                      variant="subtle"
                      color="red"
                      disabled={form.stages.length === 1}
                      onClick={() =>
                        setForm((f) => ({ ...f, stages: f.stages.filter((_, j) => j !== i) }))
                      }
                      aria-label={`Remove stage ${i + 1}`}
                    >
                      <IconTrash size={16} />
                    </ActionIcon>
                  </Tooltip>
                </Group>
                {stage.steps.map((step, k) => (
                  <StepEditor
                    key={k}
                    label={`Step ${i + 1}.${k + 1}`}
                    step={step}
                    envOptions={envOptions}
                    groupOptions={groupOptions}
                    onChange={(patch) => setStep(i, k, patch)}
                    onKind={(kind) =>
                      // A new kind starts over, keeping only the step's name.
                      setStage(i, {
                        steps: stage.steps.map((st, m) =>
                          m === k
                            ? { ...newStep(kind, st.environment || defaultEnv), name: st.name }
                            : st,
                        ),
                      })
                    }
                    onRemove={
                      stage.steps.length > 1
                        ? () => setStage(i, { steps: stage.steps.filter((_, m) => m !== k) })
                        : undefined
                    }
                  />
                ))}
                <Group>
                  <Button
                    size="xs"
                    variant="light"
                    leftSection={<IconPlus size={14} />}
                    onClick={() =>
                      setStage(i, { steps: [...stage.steps, newStep("stack", defaultEnv)] })
                    }
                  >
                    Add step
                  </Button>
                </Group>
              </Stack>
            </Card>
          ))}
          <Group>
            <Button
              variant="default"
              leftSection={<IconPlus size={16} />}
              onClick={() =>
                setForm((f) => ({
                  ...f,
                  stages: [...f.stages, { name: "", steps: [newStep("stack", defaultEnv)] }],
                }))
              }
            >
              Add stage
            </Button>
          </Group>
          {save.isError && (
            <Alert color="red" title="Cannot save the procedure">
              {save.error.message}
            </Alert>
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={save.isPending} disabled={!form.name.trim()}>
              Save
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}

function StepEditor({
  label,
  step,
  envOptions,
  groupOptions,
  onChange,
  onKind,
  onRemove,
}: {
  label: string;
  step: ProcedureStep;
  envOptions: { value: string; label: string }[];
  groupOptions: { value: string; label: string }[];
  onChange: (patch: Partial<ProcedureStep>) => void;
  onKind: (kind: StepKind) => void;
  onRemove?: () => void;
}) {
  const where = step.group ? "group" : "environment";
  const build = (step.build ?? {}) as Build;
  const setBuild = (patch: Partial<Build>) => onChange({ build: { ...build, ...patch } });
  return (
    <Paper withBorder p="xs" aria-label={label}>
      <Stack gap="xs">
        <Group justify="space-between" wrap="nowrap" align="flex-end">
          <SimpleGrid cols={{ base: 1, sm: 2 }} style={{ flex: 1 }}>
            <Select
              label={`${label}: kind`}
              data={Object.entries(kindLabels).map(([value, l]) => ({ value, label: l }))}
              value={step.kind}
              allowDeselect={false}
              onChange={(v) => v && v !== step.kind && onKind(v as StepKind)}
            />
            <TextInput
              label="Step name"
              placeholder="Optional"
              value={step.name ?? ""}
              onChange={(e) => onChange({ name: e.currentTarget.value })}
            />
          </SimpleGrid>
          {onRemove && (
            <Tooltip label="Remove step">
              <ActionIcon
                variant="subtle"
                color="red"
                onClick={onRemove}
                aria-label={`Remove ${label}`}
              >
                <IconTrash size={16} />
              </ActionIcon>
            </Tooltip>
          )}
        </Group>
        {step.kind !== "notify" && step.kind !== "script" && (
          <SimpleGrid cols={{ base: 1, sm: 3 }}>
            <SegmentedControl
              size="xs"
              value={where}
              onChange={(v) =>
                v === "group"
                  ? onChange({ environment: undefined, group: Number(groupOptions[0]?.value ?? 0) })
                  : onChange({ group: undefined, environment: envOptions[0]?.value ?? "local" })
              }
              data={[
                { value: "environment", label: "Environment" },
                { value: "group", label: "Group", disabled: groupOptions.length === 0 },
              ]}
              style={{ alignSelf: "end" }}
            />
            {where === "group" ? (
              <Select
                label="Group"
                description="Every environment of the group"
                data={groupOptions}
                value={step.group ? String(step.group) : null}
                allowDeselect={false}
                onChange={(v) => v && onChange({ group: Number(v) })}
              />
            ) : (
              <Select
                label="Environment"
                data={envOptions}
                value={step.environment ?? null}
                allowDeselect={false}
                onChange={(v) => v && onChange({ environment: v })}
              />
            )}
            <TextInput
              label="Namespace"
              placeholder="The environment's default"
              value={step.namespace ?? ""}
              onChange={(e) => onChange({ namespace: e.currentTarget.value || undefined })}
            />
          </SimpleGrid>
        )}
        {(step.kind === "stack" || step.kind === "container") && (
          <SimpleGrid cols={{ base: 1, sm: 2 }}>
            <TextInput
              label={step.kind === "stack" ? "Stack" : "Container"}
              description="A name, or a pattern such as web-*"
              required
              value={step.target ?? ""}
              onChange={(e) => onChange({ target: e.currentTarget.value })}
            />
            <Select
              label="Action"
              data={step.kind === "stack" ? stackActions : containerActions}
              value={step.action ?? null}
              allowDeselect={false}
              onChange={(v) => v && onChange({ action: v })}
            />
          </SimpleGrid>
        )}
        {step.kind === "image.pull" && (
          <TextInput
            label="Image"
            placeholder="nginx:1.27"
            required
            value={step.reference ?? ""}
            onChange={(e) => onChange({ reference: e.currentTarget.value })}
          />
        )}
        {step.kind === "image.build" && (
          <Stack gap="xs">
            <SegmentedControl
              size="xs"
              value={build.source ?? "git"}
              onChange={(v) => setBuild({ source: v })}
              data={[
                { value: "git", label: "From Git" },
                { value: "dockerfile", label: "From a Dockerfile" },
              ]}
            />
            {build.source === "dockerfile" ? (
              <Textarea
                label="Dockerfile"
                required
                autosize
                minRows={3}
                ff="monospace"
                value={build.dockerfile ?? ""}
                onChange={(e) => setBuild({ dockerfile: e.currentTarget.value })}
              />
            ) : (
              <SimpleGrid cols={{ base: 1, sm: 2 }}>
                <TextInput
                  label="Repository"
                  required
                  value={build.url ?? ""}
                  onChange={(e) => setBuild({ url: e.currentTarget.value })}
                />
                <TextInput
                  label="Branch, tag or commit"
                  value={build.ref ?? ""}
                  onChange={(e) => setBuild({ ref: e.currentTarget.value || undefined })}
                />
                <TextInput
                  label="Context directory"
                  value={build.context ?? ""}
                  onChange={(e) => setBuild({ context: e.currentTarget.value || undefined })}
                />
                <TextInput
                  label="Dockerfile path"
                  value={build.file ?? ""}
                  onChange={(e) => setBuild({ file: e.currentTarget.value || undefined })}
                />
              </SimpleGrid>
            )}
            <Group align="flex-end">
              <TextInput
                label="Tags"
                description="Comma-separated, e.g. registry.local/app:1"
                value={(build.tags ?? []).join(", ")}
                onChange={(e) =>
                  setBuild({
                    tags: e.currentTarget.value
                      .split(",")
                      .map((t) => t.trim())
                      .filter(Boolean),
                  })
                }
                style={{ flex: 1 }}
              />
              <Checkbox
                label="Push"
                checked={!!build.push}
                onChange={(e) => setBuild({ push: e.currentTarget.checked })}
              />
            </Group>
          </Stack>
        )}
        {step.kind === "host.script" && (
          <Group align="flex-start" grow>
            <Textarea
              label="Script"
              description="Runs as root on the host (host:exec)"
              required
              autosize
              minRows={2}
              ff="monospace"
              value={step.script ?? ""}
              onChange={(e) => onChange({ script: e.currentTarget.value })}
            />
            <NumberInput
              label="Timeout, seconds"
              min={0}
              max={86400}
              maw={180}
              value={step.timeout ?? ""}
              onChange={(v) => onChange({ timeout: typeof v === "number" ? v : undefined })}
            />
          </Group>
        )}
        {step.kind === "script" && (
          <Stack gap={4}>
            <Text size="sm" fw={500}>
              Script
            </Text>
            <Text size="xs" c="dimmed">
              JavaScript with <Code>nerdui.get/post/put/patch/delete(path, body)</Code> (paths under
              /api/v1), <Code>nerdui.wait(job)</Code>, <Code>nerdui.run(method, path, body)</Code>,{" "}
              <Code>nerdui.sleep(ms)</Code> and <Code>log(…)</Code>. Each call needs the permissions
              of the user the procedure runs for; users, settings and environments are never
              available. Press Ctrl+Space for completions.
            </Text>
            <Suspense fallback={<Loader size="sm" />}>
              <ScriptEditor
                label={`${label}: script`}
                value={step.script ?? ""}
                onChange={(v) => onChange({ script: v })}
              />
            </Suspense>
            <NumberInput
              label="Timeout, seconds"
              description="600 by default"
              min={0}
              max={86400}
              maw={220}
              value={step.timeout ?? ""}
              onChange={(v) => onChange({ timeout: typeof v === "number" ? v : undefined })}
            />
          </Stack>
        )}
        {step.kind === "notify" && (
          <SimpleGrid cols={{ base: 1, sm: 2 }}>
            <TextInput
              label="Title"
              required
              value={step.title ?? ""}
              onChange={(e) => onChange({ title: e.currentTarget.value })}
            />
            <Select
              label="Severity"
              data={["info", "warning", "critical"]}
              value={step.severity ?? "info"}
              allowDeselect={false}
              onChange={(v) => v && onChange({ severity: v as ProcedureStep["severity"] })}
            />
            <Textarea
              label="Message"
              autosize
              minRows={1}
              value={step.message ?? ""}
              onChange={(e) => onChange({ message: e.currentTarget.value })}
              style={{ gridColumn: "1 / -1" }}
            />
          </SimpleGrid>
        )}
        <Group gap="lg">
          <Switch
            size="xs"
            label="Disabled"
            checked={!!step.disabled}
            onChange={(e) => onChange({ disabled: e.currentTarget.checked })}
          />
          <Switch
            size="xs"
            label="Continue on error"
            checked={!!step.continueOnError}
            onChange={(e) => onChange({ continueOnError: e.currentTarget.checked })}
          />
        </Group>
      </Stack>
    </Paper>
  );
}

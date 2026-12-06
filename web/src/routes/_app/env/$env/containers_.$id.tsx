// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Button,
  Alert,
  Badge,
  Breadcrumbs,
  Checkbox,
  Group,
  Loader,
  Stack,
  Tabs,
  Text,
  Title,
} from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { IconPencil, IconTemplate } from "@tabler/icons-react";
import { createFileRoute, getRouteApi } from "@tanstack/react-router";
import { Suspense, lazy, useState } from "react";
import { notifications } from "@mantine/notifications";
import { ApiError, api, unwrap } from "../../../../api/client";
import { RouterAnchor } from "../../../../components/RouterAnchor";
import { containerInspectQuery, containersQuery, envStatusQuery } from "../../../../api/queries";
import { useContainerActions } from "../../../../features/containers/actions";
import { RowActions } from "../../../../features/containers/ContainerActions";
import { ContainerOverview } from "../../../../features/containers/ContainerOverview";
import { displayName, stateColor, statusText } from "../../../../features/containers/format";
import { FilesPanel } from "../../../../features/containers/FilesPanel";
import { inspectJSON } from "../../../../features/containers/inspect";
import { ExecPanel } from "../../../../features/containers/ExecPanel";
import { LogsPanel } from "../../../../features/containers/LogsPanel";
import { ProcessesPanel } from "../../../../features/containers/ProcessesPanel";
import { StatsPanel } from "../../../../features/containers/StatsPanel";
import { useActionRequests } from "../../../../features/containers/useActionRequests";
import { TemplateDialog, type TemplateDraft } from "../../../../features/templates/TemplateDialog";
import { useCan } from "../../../../lib/permissions";

const JsonViewer = lazy(() => import("../../../../features/containers/JsonViewer"));

const envRoute = getRouteApi("/_app/env/$env");

type Tab = "overview" | "logs" | "stats" | "processes" | "files" | "terminal" | "inspect";
const tabs: readonly Tab[] = [
  "overview",
  "logs",
  "stats",
  "processes",
  "files",
  "terminal",
  "inspect",
];
const isTab = (v: unknown): v is Tab => tabs.includes(v as Tab);

/** Container page: overview and inspect JSON (#13), logs (#14), stats (#16). */
export const Route = createFileRoute("/_app/env/$env/containers_/$id")({
  validateSearch: (search: Record<string, unknown>): { tab?: Tab; size?: boolean } => ({
    tab: isTab(search.tab) && search.tab !== "overview" ? search.tab : undefined,
    size: search.size === true || search.size === "true" ? true : undefined,
  }),
  component: ContainerPage,
});

function ContainerPage() {
  const { env, id } = Route.useParams();
  const { tab: requested = "overview", size = false } = Route.useSearch();
  const navigate = Route.useNavigate();
  const { ns } = envRoute.useSearch();
  const status = useQuery(envStatusQuery(env));
  const namespace = ns ?? status.data?.defaultNamespace ?? "default";
  const inspect = useQuery(containerInspectQuery(env, namespace, id, size));
  const list = useQuery(containersQuery(env, namespace));
  const summary = list.data?.containers.find((c) => c.id === id);
  const actions = useContainerActions(env, namespace);
  const nerdctl = status.data?.runtime?.nerdctl;
  const readOnly = !!nerdctl && !nerdctl.compatible && !nerdctl.checkSkipped;
  const tableActions = {
    ...actions,
    disabled: readOnly ? "Read-only mode: host nerdctl is incompatible" : undefined,
  };
  const { request, dialog } = useActionRequests(tableActions);
  const gone = inspect.error instanceof ApiError && inspect.error.status === 404;
  const name = summary ? displayName(summary) : inspect.data?.Name || id.slice(0, 12);
  const can = useCan();
  // Without containers:exec there are no Terminal and Files tabs (ADR-0058, #102, ADR-0064).
  const tab =
    (requested === "terminal" || requested === "files") && !can("containers:exec")
      ? "overview"
      : requested;
  const [templateDraft, setTemplateDraft] = useState<TemplateDraft | null>(null);
  const [saving, setSaving] = useState(false);
  // A container's settings as a one-service template; secrets become variables (ADR-0059).
  const saveAsTemplate = async () => {
    setSaving(true);
    try {
      const t = await unwrap(
        api.GET("/api/v1/environments/{env}/containers/{id}/template", {
          params: { path: { env, id }, query: { namespace } },
        }),
      );
      setTemplateDraft({ name, description: "", ...t });
    } catch (err) {
      notifications.show({
        color: "red",
        title: "Cannot make a template",
        message: (err as Error).message,
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <Stack>
      <Breadcrumbs>
        <RouterAnchor to="/env/$env/containers" params={{ env }} search={{ ns }}>
          Containers
        </RouterAnchor>
        <Text>{name}</Text>
      </Breadcrumbs>
      <Group justify="space-between">
        <Group gap="sm">
          <Title order={2}>{name}</Title>
          {summary && (
            <Badge color={stateColor[summary.state]} variant="light">
              {statusText(summary)}
            </Badge>
          )}
          {inspect.isFetching && !inspect.isPending && <Loader size="xs" aria-label="Refreshing" />}
        </Group>
        {summary && (
          <Group gap="xs">
            {!summary.compose?.project && can("containers:write") && (
              <Button
                onClick={() =>
                  void navigate({
                    to: "/env/$env/containers/$id/edit",
                    params: { env, id: summary.id },
                    search: { ns },
                  })
                }
                variant="default"
                size="xs"
                leftSection={<IconPencil size={14} />}
                disabled={readOnly}
              >
                Edit
              </Button>
            )}
            {can("stacks:write") && (
              <Button
                onClick={() => void saveAsTemplate()}
                variant="default"
                size="xs"
                loading={saving}
                leftSection={<IconTemplate size={14} />}
              >
                Save as template
              </Button>
            )}
            <RowActions container={summary} actions={tableActions} request={request} />
          </Group>
        )}
      </Group>
      {dialog}
      <TemplateDialog draft={templateDraft} onClose={() => setTemplateDraft(null)} />

      {inspect.isPending && <Loader aria-label="Loading" />}
      {gone && (
        <Alert color="gray" title="Container not found">
          It may have been removed.{" "}
          <RouterAnchor to="/env/$env/containers" params={{ env }} search={{ ns }}>
            Back to containers
          </RouterAnchor>
        </Alert>
      )}
      {inspect.isError && !gone && (
        <Alert color="red" title="Cannot inspect container">
          {inspect.error.message}
        </Alert>
      )}

      {inspect.data && (
        <Tabs
          value={tab}
          onChange={(t) =>
            void navigate({
              search: (s) => ({ ...s, tab: isTab(t) && t !== "overview" ? t : undefined }),
              replace: true,
            })
          }
          keepMounted={false}
        >
          <Tabs.List mb="md">
            <Tabs.Tab value="overview">Overview</Tabs.Tab>
            <Tabs.Tab value="logs">Logs</Tabs.Tab>
            <Tabs.Tab value="stats">Stats</Tabs.Tab>
            <Tabs.Tab value="processes">Processes</Tabs.Tab>
            {can("containers:exec") && <Tabs.Tab value="files">Files</Tabs.Tab>}
            {can("containers:exec") && <Tabs.Tab value="terminal">Terminal</Tabs.Tab>}
            <Tabs.Tab value="inspect">Inspect</Tabs.Tab>
          </Tabs.List>
          <Tabs.Panel value="overview">
            <ContainerOverview inspect={inspect.data} namespace={namespace} />
          </Tabs.Panel>
          <Tabs.Panel value="logs">
            <LogsPanel
              env={env}
              id={inspect.data.Id}
              name={name}
              namespace={namespace}
              running={
                summary ? summary.state === "running" : inspect.data.State?.Status === "running"
              }
            />
          </Tabs.Panel>
          <Tabs.Panel value="stats">
            <StatsPanel
              env={env}
              id={inspect.data.Id}
              namespace={namespace}
              running={
                summary ? summary.state === "running" : inspect.data.State?.Status === "running"
              }
            />
          </Tabs.Panel>
          <Tabs.Panel value="processes">
            <ProcessesPanel
              env={env}
              id={inspect.data.Id}
              namespace={namespace}
              running={
                summary ? summary.state === "running" : inspect.data.State?.Status === "running"
              }
            />
          </Tabs.Panel>
          <Tabs.Panel value="files">
            {tab === "files" && (
              <FilesPanel
                env={env}
                id={inspect.data.Id}
                namespace={namespace}
                running={
                  summary ? summary.state === "running" : inspect.data.State?.Status === "running"
                }
                enabled={status.data?.features.exec ?? true}
              />
            )}
          </Tabs.Panel>
          <Tabs.Panel value="terminal">
            <ExecPanel
              env={env}
              id={inspect.data.Id}
              namespace={namespace}
              running={
                summary ? summary.state === "running" : inspect.data.State?.Status === "running"
              }
              enabled={status.data?.features.exec ?? true}
            />
          </Tabs.Panel>
          <Tabs.Panel value="inspect">
            <Stack gap="xs">
              <Checkbox
                label="Include sizes (SizeRw, SizeRootFs; slow for large containers)"
                checked={size}
                onChange={(e) =>
                  void navigate({
                    search: (s) => ({ ...s, size: e.currentTarget.checked || undefined }),
                    replace: true,
                  })
                }
              />
              <Suspense fallback={<Loader aria-label="Loading viewer" />}>
                <JsonViewer value={inspectJSON(inspect.data)} label={`Inspect ${name}`} />
              </Suspense>
            </Stack>
          </Tabs.Panel>
        </Tabs>
      )}
    </Stack>
  );
}

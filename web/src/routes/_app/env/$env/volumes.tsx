// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Badge,
  Button,
  Group,
  Loader,
  Stack,
  Table,
  Text,
  Title,
  Tooltip,
} from "@mantine/core";
import { useDisclosure, useLocalStorage } from "@mantine/hooks";
import { IconArchive, IconFolderOpen, IconPlus, IconRuler, IconTrash } from "@tabler/icons-react";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute, getRouteApi } from "@tanstack/react-router";
import { useState } from "react";
import { envStatusQuery, volumesQuery, type Volume } from "../../../../api/queries";
import { ListToolbar } from "../../../../components/ListToolbar";
import { RouterAnchor } from "../../../../components/RouterAnchor";
import type { UsageFilter } from "../../../../features/images/format";
import { formatBytes } from "../../../../features/system/info";
import { CreateVolumeDialog, RemoveVolumeDialog } from "../../../../features/volumes/VolumeDialogs";
import { VolumeBrowser } from "../../../../features/volumes/VolumeBrowser";
import { VolumeBackupsDialog } from "../../../../features/volumes/VolumeBackupsDialog";
import { Time } from "../../../../components/Time";
import { ALL_NAMESPACES, CHOOSE_NAMESPACE } from "../../../../lib/namespace";
import { useCan } from "../../../../lib/permissions";

const envRoute = getRouteApi("/_app/env/$env");

/** Volumes of a namespace (#57): which containers use them, sizes on demand. */
export const Route = createFileRoute("/_app/env/$env/volumes")({
  component: VolumesPage,
});

function VolumesPage() {
  const { env } = Route.useParams();
  const { ns } = envRoute.useSearch();
  const status = useQuery(envStatusQuery(env));
  const namespace = ns ?? status.data?.defaultNamespace ?? "default";
  const list = useQuery(volumesQuery(env, namespace));
  const [withSizes, setWithSizes] = useState(false);
  const sizes = useQuery({ ...volumesQuery(env, namespace, true), enabled: withSizes });
  // With all namespaces (#276), the same name can exist in several.
  const allNamespaces = namespace === ALL_NAMESPACES;
  const volumeKey = (v: Volume) => `${v.namespace}/${v.name}`;
  const sizeOf = new Map(sizes.data?.volumes.map((v) => [volumeKey(v), v.size]));
  const [creating, { open, close }] = useDisclosure();
  const [removing, setRemoving] = useState<Volume>();
  const [browsing, setBrowsing] = useState<Volume>();
  const [backingUp, setBackingUp] = useState<Volume>();
  const nerdctl = status.data?.runtime?.nerdctl;
  const readOnly = !!nerdctl && !nerdctl.compatible && !nerdctl.checkSkipped;
  const createBlocked = readOnly
    ? "Read-only mode: host nerdctl is incompatible"
    : allNamespaces
      ? CHOOSE_NAMESPACE
      : undefined;
  // Browsing, backups and changes run a helper container: volumes:write (ADR-0058).
  const write = useCan()("volumes:write");
  // Same filter as on the Images page; a volume is used when containers mount it.
  const [usage, setUsage] = useLocalStorage<UsageFilter>({
    key: "nerdui.volumes.usage",
    defaultValue: "all",
  });
  const [search, setSearch] = useState("");
  const all = list.data?.volumes ?? [];
  const usedCount = all.filter((v) => v.containers.length > 0).length;
  const query = search.trim().toLowerCase();
  const shown = all.filter(
    (v) =>
      (usage === "all" || v.containers.length > 0 === (usage === "used")) &&
      (!query || volumeSearchText(v, allNamespaces).includes(query)),
  );
  // Known once sizes are calculated.
  const totalSize = sizes.data
    ? all.reduce((sum, v) => sum + (sizeOf.get(volumeKey(v)) ?? 0), 0)
    : undefined;

  return (
    <Stack>
      <Group justify="space-between">
        <Group gap="xs">
          <Title order={2}>Volumes</Title>
          {list.isFetching && !list.isPending && <Loader size="xs" aria-label="Refreshing" />}
        </Group>
        <Group gap="sm">
          <Button
            variant="default"
            leftSection={<IconRuler size={16} />}
            loading={sizes.isFetching}
            onClick={() => (withSizes ? void sizes.refetch() : setWithSizes(true))}
          >
            Calculate sizes
          </Button>
          {write && (
            <Tooltip label={createBlocked} disabled={!createBlocked}>
              <Button
                leftSection={<IconPlus size={16} />}
                onClick={open}
                disabled={!!createBlocked}
              >
                Create volume
              </Button>
            </Tooltip>
          )}
        </Group>
      </Group>
      {list.isPending && <Loader aria-label="Loading" />}
      {list.isError && (
        <Alert color="red" title="Cannot read volumes">
          {list.error.message}
        </Alert>
      )}
      {sizes.isError && (
        <Alert color="red" title="Cannot calculate sizes">
          {sizes.error.message}
        </Alert>
      )}
      {list.data && (
        <div>
          <ListToolbar
            searchLabel="Search volumes"
            placeholder="Search name, label, container…"
            search={search}
            onSearch={setSearch}
            usageLabel="Volume usage filter"
            usage={usage}
            onUsage={setUsage}
            total={all.length}
            used={usedCount}
          >
            {totalSize != null && (
              <Text size="sm" c="dimmed">
                {formatBytes(totalSize)} in total
              </Text>
            )}
          </ListToolbar>
          <Table striped verticalSpacing="xs">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Name</Table.Th>
                {allNamespaces && <Table.Th>Namespace</Table.Th>}
                <Table.Th>Used by</Table.Th>
                <Table.Th>Size</Table.Th>
                <Table.Th>Created</Table.Th>
                <Table.Th w={80} />
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {shown.length === 0 && (
                <Table.Tr>
                  <Table.Td colSpan={allNamespaces ? 6 : 5}>
                    <Text c="dimmed" ta="center" py="md">
                      {all.length === 0
                        ? allNamespaces
                          ? "No volumes."
                          : "No volumes in this namespace."
                        : "No volumes match the filters."}
                    </Text>
                  </Table.Td>
                </Table.Tr>
              )}
              {shown.map((v) => {
                const size = sizeOf.get(volumeKey(v));
                const used = v.containers.length > 0;
                return (
                  <Table.Tr key={volumeKey(v)}>
                    <Table.Td>
                      <Group gap={6} wrap="nowrap">
                        <Text
                          size="sm"
                          fw={500}
                          title={v.mountpoint}
                          style={{ wordBreak: "break-all" }}
                        >
                          {v.name}
                        </Text>
                        {v.anonymous && (
                          <Badge size="xs" variant="outline" color="gray">
                            anonymous
                          </Badge>
                        )}
                      </Group>
                      {Object.keys(v.labels).length > 0 && (
                        <Text size="xs" c="dimmed">
                          {Object.entries(v.labels)
                            .map(([k, val]) => (val ? `${k}=${val}` : k))
                            .join(", ")}
                        </Text>
                      )}
                    </Table.Td>
                    {allNamespaces && (
                      <Table.Td>
                        <Badge variant="outline" color="gray" size="sm">
                          {v.namespace}
                        </Badge>
                      </Table.Td>
                    )}
                    <Table.Td>
                      {used ? (
                        <Group gap={6}>
                          {v.containers.map((c) => (
                            <RouterAnchor
                              key={c.id}
                              to="/env/$env/containers/$id"
                              params={{ env, id: c.id }}
                              search={{ ns: v.namespace }}
                              size="sm"
                              title={c.id}
                            >
                              {c.name || c.id.slice(0, 12)}
                            </RouterAnchor>
                          ))}
                        </Group>
                      ) : (
                        <Text size="sm" c="dimmed">
                          unused
                        </Text>
                      )}
                    </Table.Td>
                    <Table.Td>
                      <Text size="sm">{size != null ? formatBytes(size) : "—"}</Text>
                    </Table.Td>
                    <Table.Td>
                      {v.createdAt ? <Time value={v.createdAt} /> : <Text size="sm">—</Text>}
                    </Table.Td>
                    <Table.Td>
                      {write && (
                        <Group gap={4} wrap="nowrap">
                          <Tooltip label="Browse files">
                            <ActionIcon
                              variant="subtle"
                              color="gray"
                              aria-label={`Browse ${v.name}`}
                              onClick={() => setBrowsing(v)}
                            >
                              <IconFolderOpen size={16} />
                            </ActionIcon>
                          </Tooltip>
                          <Tooltip label="Backups">
                            <ActionIcon
                              variant="subtle"
                              color="gray"
                              aria-label={`Backups of ${v.name}`}
                              onClick={() => setBackingUp(v)}
                            >
                              <IconArchive size={16} />
                            </ActionIcon>
                          </Tooltip>
                          <Tooltip
                            label={
                              used
                                ? "Used by containers: remove them first"
                                : readOnly
                                  ? "Read-only mode"
                                  : "Remove"
                            }
                          >
                            <ActionIcon
                              variant="subtle"
                              color="red"
                              aria-label={`Remove ${v.name}`}
                              disabled={used || readOnly}
                              onClick={() => setRemoving(v)}
                            >
                              <IconTrash size={16} />
                            </ActionIcon>
                          </Tooltip>
                        </Group>
                      )}
                    </Table.Td>
                  </Table.Tr>
                );
              })}
            </Table.Tbody>
          </Table>
        </div>
      )}
      <CreateVolumeDialog env={env} namespace={namespace} opened={creating} onClose={close} />
      <VolumeBrowser
        env={env}
        namespace={browsing?.namespace ?? namespace}
        volume={browsing?.name}
        onClose={() => setBrowsing(undefined)}
      />
      <VolumeBackupsDialog
        env={env}
        namespace={backingUp?.namespace ?? namespace}
        volume={backingUp?.name}
        readOnly={readOnly}
        onClose={() => setBackingUp(undefined)}
      />
      <RemoveVolumeDialog
        env={env}
        namespace={removing?.namespace ?? namespace}
        volume={removing}
        onClose={() => setRemoving(undefined)}
      />
    </Stack>
  );
}

/** What the search on the Volumes page looks in (#288). */
function volumeSearchText(v: Volume, withNamespace: boolean): string {
  return [
    v.name,
    v.mountpoint,
    ...Object.entries(v.labels).map(([k, val]) => `${k}=${val}`),
    ...v.containers.map((c) => c.name),
    withNamespace ? v.namespace : "",
  ]
    .join(" ")
    .toLowerCase();
}

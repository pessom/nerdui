// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Anchor,
  Autocomplete,
  Badge,
  Button,
  Code,
  Group,
  Loader,
  Modal,
  Paper,
  Stack,
  Table,
  Text,
  TextInput,
  Title,
  Tooltip,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import {
  IconArrowLeft,
  IconCopy,
  IconDownload,
  IconInfoCircle,
  IconSearch,
  IconStarFilled,
  IconTrash,
} from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { api, unwrap } from "../../api/client";
import type { Registry } from "../../api/queries";
import { Time } from "../../components/Time";
import { useCan } from "../../lib/permissions";
import { ImageJobDialog } from "../images/ImageJobDialog";
import { formatBytes } from "../system/info";
import { browseKey, imageReference, registryHost } from "./browse";

/**
 * Searches a registry and browses a repository's tags, with pulls, copies and deletes of tags
 * (#50, #94, ADR-0066). Requests use the host's logins.
 */
export function RegistryBrowser({
  env,
  namespace,
  registries,
}: {
  env: string;
  namespace: string;
  registries: Registry[];
}) {
  const [registry, setRegistry] = useState("docker.io");
  const [query, setQuery] = useState("");
  const [searched, setSearched] = useState<{ registry: string; q: string }>();
  const [repo, setRepo] = useState<string>();
  const options = Array.from(
    new Set(["docker.io", ...registries.map((r) => registryHost(r.server))]),
  );
  const reg = registryHost(registry);

  const search = useQuery({
    queryKey: browseKey(env, "search", searched?.registry ?? "", searched?.q ?? ""),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/registries/browse/search", {
          params: { path: { env }, query: { registry: searched!.registry, q: searched!.q } },
        }),
      ),
    enabled: !!searched,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setRepo(undefined);
    setSearched({ registry: reg, q: query.trim() });
  };
  const openByName = () => {
    if (query.trim()) setRepo(query.trim());
  };

  return (
    <Paper withBorder p="md" component="section" aria-label="Browse registry">
      <Stack>
        <Title order={3}>Browse</Title>
        <form onSubmit={submit}>
          <Group align="flex-end" gap="xs" wrap="wrap">
            <Autocomplete
              label="Registry"
              w={240}
              data={options}
              value={registry}
              onChange={setRegistry}
            />
            <TextInput
              label={reg === "docker.io" ? "Search Docker Hub" : "Repository or filter"}
              placeholder={reg === "docker.io" ? "e.g. postgres" : "e.g. team/app"}
              w={260}
              value={query}
              onChange={(e) => setQuery(e.currentTarget.value)}
            />
            <Button type="submit" leftSection={<IconSearch size={16} />}>
              Search
            </Button>
            <Button variant="default" onClick={openByName} disabled={!query.trim()}>
              Open repository
            </Button>
          </Group>
        </form>
        {repo ? (
          <Tags
            env={env}
            namespace={namespace}
            registry={reg}
            repo={repo}
            onBack={() => setRepo(undefined)}
          />
        ) : (
          <>
            {search.isFetching && <Loader size="sm" aria-label="Searching" />}
            {search.isError && <Alert color="red">{search.error.message}</Alert>}
            {search.data && (
              <Table striped highlightOnHover verticalSpacing={4} aria-label="Repositories">
                <Table.Tbody>
                  {search.data.repositories.length === 0 && (
                    <Table.Tr>
                      <Table.Td>
                        <Text size="sm" c="dimmed">
                          No repository found.
                        </Text>
                      </Table.Td>
                    </Table.Tr>
                  )}
                  {search.data.repositories.map((r) => (
                    <Table.Tr key={r.name}>
                      <Table.Td>
                        <Group gap={6} wrap="nowrap">
                          <Anchor component="button" size="sm" onClick={() => setRepo(r.name)}>
                            {r.name}
                          </Anchor>
                          {r.official && (
                            <Badge size="xs" variant="light">
                              official
                            </Badge>
                          )}
                        </Group>
                        {r.description && (
                          <Text size="xs" c="dimmed" lineClamp={1}>
                            {r.description}
                          </Text>
                        )}
                      </Table.Td>
                      <Table.Td w={90}>
                        {r.stars != null && r.stars > 0 && (
                          <Group gap={4} wrap="nowrap">
                            <IconStarFilled size={12} />
                            <Text size="xs">{r.stars}</Text>
                          </Group>
                        )}
                      </Table.Td>
                    </Table.Tr>
                  ))}
                </Table.Tbody>
              </Table>
            )}
          </>
        )}
      </Stack>
    </Paper>
  );
}

function Tags({
  env,
  namespace,
  registry,
  repo,
  onBack,
}: {
  env: string;
  namespace: string;
  registry: string;
  repo: string;
  onBack: () => void;
}) {
  const write = useCan()("registries:write");
  const queryClient = useQueryClient();
  const [details, setDetails] = useState<string>();
  const [pulling, setPulling] = useState<string>();
  const [copying, setCopying] = useState<string>();
  const [deleting, setDeleting] = useState<string>();
  const tagsKey = browseKey(env, "tags", registry, repo);
  const tags = useQuery({
    queryKey: tagsKey,
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/registries/browse/tags", {
          params: { path: { env }, query: { registry, repository: repo } },
        }),
      ),
  });
  const hub = registry === "docker.io";
  return (
    <Stack gap="xs">
      <Group justify="space-between">
        <Button variant="subtle" leftSection={<IconArrowLeft size={16} />} onClick={onBack}>
          Back
        </Button>
        <Code>{imageReference(registry, repo, "")}</Code>
      </Group>
      {tags.isPending && <Loader size="sm" aria-label="Loading tags" />}
      {tags.isError && <Alert color="red">{tags.error.message}</Alert>}
      {tags.data && (
        <Table striped verticalSpacing={4} aria-label="Tags">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Tag</Table.Th>
              {hub && <Table.Th>Size</Table.Th>}
              {hub && <Table.Th>Updated</Table.Th>}
              <Table.Th w={140} />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {tags.data.tags.length === 0 && (
              <Table.Tr>
                <Table.Td colSpan={4}>
                  <Text size="sm" c="dimmed">
                    No tags.
                  </Text>
                </Table.Td>
              </Table.Tr>
            )}
            {tags.data.tags.map((t) => (
              <Table.Tr key={t.name}>
                <Table.Td>
                  <Text size="sm" ff="monospace">
                    {t.name}
                  </Text>
                </Table.Td>
                {hub && <Table.Td>{t.size ? formatBytes(t.size) : "—"}</Table.Td>}
                {hub && <Table.Td>{t.updated ? <Time value={t.updated} /> : "—"}</Table.Td>}
                <Table.Td>
                  <Group gap={4} wrap="nowrap" justify="flex-end">
                    <Tooltip label="Details">
                      <ActionIcon
                        variant="subtle"
                        color="gray"
                        aria-label={`Details of ${t.name}`}
                        onClick={() => setDetails(t.name)}
                      >
                        <IconInfoCircle size={16} />
                      </ActionIcon>
                    </Tooltip>
                    <Tooltip label="Pull to this host">
                      <ActionIcon
                        variant="subtle"
                        color="gray"
                        aria-label={`Pull ${t.name}`}
                        onClick={() => setPulling(t.name)}
                      >
                        <IconDownload size={16} />
                      </ActionIcon>
                    </Tooltip>
                    {write && (
                      <Tooltip label="Copy to a new tag">
                        <ActionIcon
                          variant="subtle"
                          color="gray"
                          aria-label={`Copy ${t.name}`}
                          onClick={() => setCopying(t.name)}
                        >
                          <IconCopy size={16} />
                        </ActionIcon>
                      </Tooltip>
                    )}
                    {write && !hub && (
                      <Tooltip label="Delete">
                        <ActionIcon
                          variant="subtle"
                          color="red"
                          aria-label={`Delete ${t.name}`}
                          onClick={() => setDeleting(t.name)}
                        >
                          <IconTrash size={16} />
                        </ActionIcon>
                      </Tooltip>
                    )}
                  </Group>
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
      <TagDetails
        env={env}
        registry={registry}
        repo={repo}
        tag={details}
        onClose={() => setDetails(undefined)}
      />
      {pulling && (
        <ImageJobDialog
          key={pulling}
          kind="pull"
          env={env}
          namespace={namespace}
          opened
          initialReference={imageReference(registry, repo, pulling)}
          onClose={() => setPulling(undefined)}
        />
      )}
      <CopyTagDialog
        env={env}
        registry={registry}
        repo={repo}
        tag={copying}
        onClose={() => setCopying(undefined)}
        onDone={() => void queryClient.invalidateQueries({ queryKey: tagsKey })}
      />
      <DeleteTagDialog
        env={env}
        registry={registry}
        repo={repo}
        tag={deleting}
        onClose={() => setDeleting(undefined)}
        onDone={() => void queryClient.invalidateQueries({ queryKey: tagsKey })}
      />
    </Stack>
  );
}

function TagDetails({
  env,
  registry,
  repo,
  tag,
  onClose,
}: {
  env: string;
  registry: string;
  repo: string;
  tag?: string;
  onClose: () => void;
}) {
  const detail = useQuery({
    queryKey: browseKey(env, "tag", registry, repo, tag ?? ""),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/registries/browse/tag", {
          params: { path: { env }, query: { registry, repository: repo, tag: tag ?? "" } },
        }),
      ),
    enabled: !!tag,
  });
  const d = detail.data;
  return (
    <Modal
      opened={!!tag}
      onClose={onClose}
      title={tag && imageReference(registry, repo, tag)}
      size="lg"
    >
      {detail.isPending && <Loader size="sm" aria-label="Loading" />}
      {detail.isError && <Alert color="red">{detail.error.message}</Alert>}
      {d && (
        <Stack gap="xs">
          <Text size="sm">
            Digest: <Code>{d.digest}</Code>
          </Text>
          <Text size="sm">
            Type: <Code>{d.mediaType}</Code>
          </Text>
          {d.created && (
            <Text size="sm">
              Created: <Time value={d.created} />
            </Text>
          )}
          {d.size != null && d.size > 0 && <Text size="sm">Size: {formatBytes(d.size)}</Text>}
          {d.platforms && d.platforms.length > 0 && (
            <Table verticalSpacing={2} aria-label="Platforms">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Platform</Table.Th>
                  <Table.Th>Size</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {d.platforms.map((p) => (
                  <Table.Tr key={p.digest}>
                    <Table.Td>
                      {[p.os, p.architecture, p.variant].filter(Boolean).join("/")}
                    </Table.Td>
                    <Table.Td>{p.size ? formatBytes(p.size) : "—"}</Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          )}
        </Stack>
      )}
    </Modal>
  );
}

function CopyTagDialog({
  env,
  registry,
  repo,
  tag,
  onClose,
  onDone,
}: {
  env: string;
  registry: string;
  repo: string;
  tag?: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [newTag, setNewTag] = useState("");
  const copy = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/api/v1/environments/{env}/registries/browse/retag", {
          params: { path: { env } },
          body: { registry, repository: repo, tag: tag ?? "", newTag: newTag.trim() },
        }),
      ),
    onSuccess: () => {
      notifications.show({ color: "teal", message: `Tagged ${repo}:${newTag.trim()}` });
      setNewTag("");
      onDone();
      onClose();
    },
  });
  return (
    <Modal opened={!!tag} onClose={onClose} title={tag && `Copy ${repo}:${tag}`}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          copy.mutate();
        }}
      >
        <Stack>
          <TextInput
            label="New tag"
            description="Points to the same image; nothing is pulled or pushed."
            required
            value={newTag}
            onChange={(e) => setNewTag(e.currentTarget.value)}
          />
          {copy.isError && <Alert color="red">{copy.error.message}</Alert>}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={copy.isPending}>
              Copy
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}

function DeleteTagDialog({
  env,
  registry,
  repo,
  tag,
  onClose,
  onDone,
}: {
  env: string;
  registry: string;
  repo: string;
  tag?: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const del = useMutation({
    mutationFn: () =>
      unwrap(
        api.DELETE("/api/v1/environments/{env}/registries/browse/tag", {
          params: { path: { env }, query: { registry, repository: repo, tag: tag ?? "" } },
        }),
      ),
    onSuccess: () => {
      notifications.show({ color: "teal", message: `Deleted ${repo}:${tag}` });
      onDone();
      onClose();
    },
  });
  return (
    <Modal opened={!!tag} onClose={onClose} title={tag && `Delete ${repo}:${tag}?`}>
      <Stack>
        <Text size="sm">
          The registry deletes the image this tag points to: other tags of the same image go with
          it. Running containers keep their copy; the registry frees the space at its next garbage
          collection.
        </Text>
        {del.isError && <Alert color="red">{del.error.message}</Alert>}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>
            Cancel
          </Button>
          <Button color="red" loading={del.isPending} onClick={() => del.mutate()}>
            Delete
          </Button>
        </Group>
      </Stack>
    </Modal>
  );
}

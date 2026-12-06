// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Anchor,
  Breadcrumbs,
  Button,
  Code,
  FileButton,
  Group,
  Loader,
  ScrollArea,
  Stack,
  Table,
  Text,
  Tooltip,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import {
  IconArrowLeft,
  IconDownload,
  IconFile,
  IconFolder,
  IconLink,
  IconQuestionMark,
  IconRefresh,
  IconUpload,
} from "@tabler/icons-react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import type { components } from "../../api/client";
import { Time } from "../../components/Time";
import { formatBytes } from "../system/info";

export type FileEntry = components["schemas"]["VolumeEntry"];
type Listing = { entries: FileEntry[]; truncated: boolean };
type Preview = { size: number; content: string; binary: boolean; truncated: boolean };

function join(dir: string, name: string) {
  return dir === "/" ? `/${name}` : `${dir}/${name}`;
}

const icons = {
  dir: IconFolder,
  file: IconFile,
  symlink: IconLink,
  other: IconQuestionMark,
} as const;

/**
 * A browser of files with previews and downloads, of a volume (#58, ADR-0045) or inside a
 * container (#21, ADR-0064), and uploads where the source takes them.
 */
export function FileBrowser({
  queryKey,
  rootLabel,
  tableLabel,
  downloadAllLabel,
  note,
  list,
  preview: readPreview,
  downloadUrl,
  upload,
}: {
  /** Identifies the source in the query cache. */
  queryKey: readonly unknown[];
  rootLabel: string;
  tableLabel: string;
  downloadAllLabel: string;
  note?: ReactNode;
  list: (dir: string) => Promise<Listing>;
  preview: (file: string) => Promise<Preview>;
  downloadUrl: (path: string) => string;
  /** Writes files into a directory; without it the browser is read-only. */
  upload?: (dir: string, files: File[]) => Promise<unknown>;
}) {
  const [dir, setDir] = useState("/");
  const [file, setFile] = useState<string>();
  const listing = useQuery({
    queryKey: [...queryKey, "files", dir],
    queryFn: () => list(dir),
  });
  const preview = useQuery({
    queryKey: [...queryKey, "preview", file],
    queryFn: () => readPreview(file ?? ""),
    enabled: !!file,
  });
  const send = useMutation({
    mutationFn: (files: File[]) => upload!(dir, files).then(() => files.length),
    onSuccess: (n) => {
      notifications.show({ color: "teal", message: `${n} ${n === 1 ? "file" : "files"} uploaded` });
      void listing.refetch();
    },
  });
  const parts = dir.split("/").filter(Boolean);

  const open = (e: FileEntry) => {
    const p = join(dir, e.name);
    // The server resolves symlinks inside the source.
    const type = e.type === "symlink" ? e.targetType : e.type;
    if (type === "dir") setDir(p);
    else if (type === "file") setFile(p);
  };

  return (
    <>
      {file ? (
        <Stack>
          <Group justify="space-between">
            <Button
              variant="subtle"
              leftSection={<IconArrowLeft size={16} />}
              onClick={() => setFile(undefined)}
            >
              Back to {dir}
            </Button>
            <Button
              component="a"
              href={downloadUrl(file)}
              download
              variant="default"
              leftSection={<IconDownload size={16} />}
            >
              Download
            </Button>
          </Group>
          <Text ff="monospace" size="sm" style={{ wordBreak: "break-all" }}>
            {file}
          </Text>
          {preview.isPending && <Loader size="sm" aria-label="Loading" />}
          {preview.isError && <Alert color="red">{preview.error.message}</Alert>}
          {preview.data &&
            (preview.data.binary ? (
              <Text size="sm" c="dimmed">
                Binary file, {formatBytes(preview.data.size)}. Download it to open it.
              </Text>
            ) : (
              <>
                <ScrollArea.Autosize mah="60vh">
                  <Code block aria-label="File content">
                    {preview.data.content}
                  </Code>
                </ScrollArea.Autosize>
                {preview.data.truncated && (
                  <Text size="xs" c="dimmed">
                    Showing the first 256 KiB of {formatBytes(preview.data.size)}.
                  </Text>
                )}
              </>
            ))}
        </Stack>
      ) : (
        <Stack>
          <Group justify="space-between" wrap="nowrap">
            <Breadcrumbs separator="/" style={{ flexWrap: "wrap" }}>
              <Anchor component="button" size="sm" onClick={() => setDir("/")}>
                {rootLabel}
              </Anchor>
              {parts.map((p, i) => (
                <Anchor
                  key={i}
                  component="button"
                  size="sm"
                  onClick={() => setDir("/" + parts.slice(0, i + 1).join("/"))}
                >
                  {p}
                </Anchor>
              ))}
            </Breadcrumbs>
            <Group gap="xs" wrap="nowrap">
              {upload && (
                <FileButton onChange={(files) => send.mutate(files)} multiple>
                  {(props) => (
                    <Button
                      {...props}
                      size="xs"
                      variant="default"
                      loading={send.isPending}
                      leftSection={<IconUpload size={14} />}
                    >
                      Upload
                    </Button>
                  )}
                </FileButton>
              )}
              <Tooltip label="Refresh">
                <ActionIcon
                  variant="default"
                  aria-label="Refresh"
                  onClick={() => void listing.refetch()}
                  loading={listing.isFetching}
                >
                  <IconRefresh size={14} />
                </ActionIcon>
              </Tooltip>
              <Button
                component="a"
                href={downloadUrl(dir)}
                download
                size="xs"
                variant="default"
                leftSection={<IconDownload size={14} />}
              >
                {dir === "/" ? downloadAllLabel : "Download folder"}
              </Button>
            </Group>
          </Group>
          {note}
          {send.isError && <Alert color="red">{send.error.message}</Alert>}
          {listing.isPending && <Loader size="sm" aria-label="Loading" />}
          {listing.isError && <Alert color="red">{listing.error.message}</Alert>}
          {listing.data && (
            <ScrollArea.Autosize mah="60vh">
              <Table striped highlightOnHover verticalSpacing={4} aria-label={tableLabel}>
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th>Name</Table.Th>
                    <Table.Th>Size</Table.Th>
                    <Table.Th>Mode</Table.Th>
                    <Table.Th>Modified</Table.Th>
                    <Table.Th w={40} />
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {listing.data.entries.length === 0 && (
                    <Table.Tr>
                      <Table.Td colSpan={5}>
                        <Text size="sm" c="dimmed" ta="center">
                          Empty directory.
                        </Text>
                      </Table.Td>
                    </Table.Tr>
                  )}
                  {listing.data.entries.map((e) => {
                    const Icon = icons[e.type];
                    const p = join(dir, e.name);
                    return (
                      <Table.Tr key={e.name}>
                        <Table.Td>
                          <Group gap={6} wrap="nowrap">
                            <Icon size={16} aria-hidden />
                            {e.type === "other" || (e.type === "symlink" && !e.targetType) ? (
                              <Text size="sm">{e.name}</Text>
                            ) : (
                              <Anchor
                                component="button"
                                size="sm"
                                onClick={() => open(e)}
                                style={{ wordBreak: "break-all", textAlign: "left" }}
                              >
                                {e.name}
                              </Anchor>
                            )}
                            {e.target && (
                              <Text size="xs" c="dimmed" ff="monospace">
                                → {e.target}
                              </Text>
                            )}
                          </Group>
                        </Table.Td>
                        <Table.Td>
                          <Text size="sm">{e.type === "file" ? formatBytes(e.size) : ""}</Text>
                        </Table.Td>
                        <Table.Td>
                          <Text size="xs" ff="monospace">
                            {e.mode}
                          </Text>
                        </Table.Td>
                        <Table.Td>
                          <Time value={e.modTime} />
                        </Table.Td>
                        <Table.Td>
                          {(e.type === "file" || e.type === "dir") && (
                            <Tooltip label={e.type === "dir" ? "Download as .tar.gz" : "Download"}>
                              <ActionIcon
                                component="a"
                                href={downloadUrl(p)}
                                download
                                variant="subtle"
                                color="gray"
                                aria-label={`Download ${e.name}`}
                              >
                                <IconDownload size={16} />
                              </ActionIcon>
                            </Tooltip>
                          )}
                        </Table.Td>
                      </Table.Tr>
                    );
                  })}
                </Table.Tbody>
              </Table>
              {listing.data.truncated && (
                <Text size="xs" c="dimmed" mt="xs">
                  Only the first 5000 entries are shown.
                </Text>
              )}
            </ScrollArea.Autosize>
          )}
        </Stack>
      )}
    </>
  );
}

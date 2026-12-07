// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Anchor,
  Badge,
  Button,
  Chip,
  Group,
  Loader,
  Modal,
  ScrollArea,
  Select,
  Stack,
  Switch,
  Table,
  Text,
  TextInput,
} from "@mantine/core";
import { IconDownload, IconShieldSearch } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap } from "../../api/client";
import { keys, type Image } from "../../api/queries";
import { Time } from "../../components/Time";
import { withBase } from "../../lib/base";
import { useCan } from "../../lib/permissions";
import { useJobsPanel } from "../jobs/JobsContext";
import { scansKey, severities, severityColor, type Severity } from "./context";

/**
 * The scans of an image (#48, ADR-0067): history, findings with filters, exports and a new
 * scan.
 */
export function ScanDialog({
  env,
  image,
  readOnly,
  onClose,
}: {
  env: string;
  image?: Image;
  /** Why scanning is off (read-only mode). */
  readOnly?: string;
  onClose: () => void;
}) {
  const ns = image?.namespace ?? "";
  const write = useCan()("images:write");
  const queryClient = useQueryClient();
  const jobs = useJobsPanel();
  const [chosen, setChosen] = useState<number>();
  const history = useQuery({
    queryKey: [...scansKey(env, ns), image?.name],
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/images/scans", {
          params: { path: { env }, query: { namespace: ns, image: image?.name ?? "" } },
        }),
      ),
    enabled: !!image,
    refetchInterval: 5000,
  });
  const scanId = chosen ?? history.data?.scans[0]?.id;
  const scan = useQuery({
    queryKey: [...scansKey(env, ns), "scan", scanId],
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/images/scans/{id}", {
          params: { path: { env, id: scanId ?? 0 }, query: { namespace: ns } },
        }),
      ),
    enabled: !!image && scanId != null,
  });
  const start = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/api/v1/environments/{env}/images/scan", {
          params: { path: { env }, query: { namespace: ns } },
          body: { image: image?.name ?? "" },
        }),
      ),
    onSuccess: async ({ job }) => {
      setChosen(undefined);
      await queryClient.invalidateQueries({ queryKey: keys.jobs });
      jobs.open(job.id);
    },
  });
  const [shown, setShown] = useState<Severity[]>(["CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"]);
  const [fixable, setFixable] = useState(false);
  const [search, setSearch] = useState("");
  const close = () => {
    setChosen(undefined);
    setSearch("");
    onClose();
  };
  const s = scan.data;
  const q = search.trim().toLowerCase();
  const findings = (s?.findings ?? []).filter(
    (f) =>
      shown.includes(f.severity) &&
      (!fixable || !!f.fixed) &&
      (!q || `${f.id} ${f.package} ${f.title ?? ""} ${f.target}`.toLowerCase().includes(q)),
  );
  const exportUrl = (format: "csv" | "json") =>
    withBase(
      `/api/v1/environments/${encodeURIComponent(env)}/images/scans/${scanId}/export?${new URLSearchParams({ namespace: ns, format }).toString()}`,
    );

  return (
    <Modal
      opened={!!image}
      onClose={close}
      size="90%"
      title={image && `Vulnerabilities of ${image.name}`}
    >
      <Stack>
        <Group justify="space-between" align="flex-end">
          <Select
            label="Scan"
            w={320}
            placeholder={history.data?.scans.length === 0 ? "Not scanned yet" : undefined}
            data={(history.data?.scans ?? []).map((h) => ({
              value: String(h.id),
              label: `${new Date(h.scannedAt).toLocaleString()} — ${h.status === "ok" ? `${h.counts.critical} C, ${h.counts.high} H` : "failed"}`,
            }))}
            value={scanId != null ? String(scanId) : null}
            onChange={(v) => setChosen(v ? Number(v) : undefined)}
            allowDeselect={false}
          />
          <Group gap="xs">
            {s?.status === "ok" && (
              <>
                <Button
                  component="a"
                  href={exportUrl("csv")}
                  variant="default"
                  size="xs"
                  leftSection={<IconDownload size={14} />}
                >
                  CSV
                </Button>
                <Button
                  component="a"
                  href={exportUrl("json")}
                  variant="default"
                  size="xs"
                  leftSection={<IconDownload size={14} />}
                >
                  JSON
                </Button>
              </>
            )}
            {write && (
              <Button
                size="xs"
                leftSection={<IconShieldSearch size={14} />}
                loading={start.isPending}
                disabled={!!readOnly}
                title={readOnly}
                onClick={() => start.mutate()}
              >
                Scan now
              </Button>
            )}
          </Group>
        </Group>
        {start.isError && <Alert color="red">{start.error.message}</Alert>}
        {history.data?.scans.length === 0 && (
          <Text size="sm" c="dimmed">
            Not scanned yet. A scan runs Trivy in a temporary container; the first one downloads the
            scanner and its vulnerability database (a few hundred MB).
          </Text>
        )}
        {scan.isPending && scanId != null && <Loader size="sm" aria-label="Loading scan" />}
        {scan.isError && <Alert color="red">{scan.error.message}</Alert>}
        {s?.status === "failed" && (
          <Alert color="red" title="The scan failed">
            {s.error}
          </Alert>
        )}
        {s?.status === "ok" && (
          <>
            <Group gap="xs">
              {severities.map((sev) => (
                <Badge
                  key={sev}
                  color={severityColor[sev]}
                  variant={sev === "CRITICAL" ? "filled" : "light"}
                >
                  {sev.toLowerCase()} {countOf(s.counts, sev)}
                </Badge>
              ))}
              <Text size="sm" c="dimmed">
                {s.counts.fixable} fixable · {s.scanner} · <Time value={s.scannedAt} />
                {image && s.digest !== image.digest && " · the image changed since"}
              </Text>
            </Group>
            <Group gap="md" align="center">
              <Chip.Group multiple value={shown} onChange={(v) => setShown(v as Severity[])}>
                <Group gap={6}>
                  {severities.map((sev) => (
                    <Chip key={sev} value={sev} size="xs" color={severityColor[sev]}>
                      {sev.toLowerCase()}
                    </Chip>
                  ))}
                </Group>
              </Chip.Group>
              <Switch
                label="Fixable only"
                checked={fixable}
                onChange={(e) => setFixable(e.currentTarget.checked)}
              />
              <TextInput
                size="xs"
                placeholder="Search CVE, package…"
                aria-label="Search findings"
                value={search}
                onChange={(e) => setSearch(e.currentTarget.value)}
              />
            </Group>
            <ScrollArea.Autosize mah="55vh">
              <Table striped verticalSpacing={4} aria-label="Findings">
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th>Severity</Table.Th>
                    <Table.Th>Vulnerability</Table.Th>
                    <Table.Th>Package</Table.Th>
                    <Table.Th>Installed</Table.Th>
                    <Table.Th>Fixed in</Table.Th>
                    <Table.Th>Found in</Table.Th>
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {findings.length === 0 && (
                    <Table.Tr>
                      <Table.Td colSpan={6}>
                        <Text size="sm" c="dimmed" ta="center">
                          {s.findings?.length
                            ? "No finding matches the filters."
                            : "No vulnerabilities found."}
                        </Text>
                      </Table.Td>
                    </Table.Tr>
                  )}
                  {findings.slice(0, 1000).map((f, i) => (
                    <Table.Tr key={`${f.id}:${f.package}:${f.target}:${i}`}>
                      <Table.Td>
                        <Badge size="sm" color={severityColor[f.severity]} variant="light">
                          {f.severity.toLowerCase()}
                        </Badge>
                      </Table.Td>
                      <Table.Td>
                        {f.url ? (
                          <Anchor href={f.url} target="_blank" rel="noopener noreferrer" size="sm">
                            {f.id}
                          </Anchor>
                        ) : (
                          <Text size="sm">{f.id}</Text>
                        )}
                        {f.title && (
                          <Text size="xs" c="dimmed" lineClamp={1} title={f.title}>
                            {f.title}
                          </Text>
                        )}
                      </Table.Td>
                      <Table.Td>
                        <Text size="sm" ff="monospace">
                          {f.package}
                        </Text>
                      </Table.Td>
                      <Table.Td>
                        <Text size="sm" ff="monospace">
                          {f.installed}
                        </Text>
                      </Table.Td>
                      <Table.Td>
                        <Text size="sm" ff="monospace" c={f.fixed ? "teal" : "dimmed"}>
                          {f.fixed || "—"}
                        </Text>
                      </Table.Td>
                      <Table.Td>
                        <Text size="xs" c="dimmed" title={f.target}>
                          {f.target}
                        </Text>
                      </Table.Td>
                    </Table.Tr>
                  ))}
                </Table.Tbody>
              </Table>
              {findings.length > 1000 && (
                <Text size="xs" c="dimmed" mt="xs">
                  The first 1000 of {findings.length} are shown; the exports have all.
                </Text>
              )}
            </ScrollArea.Autosize>
          </>
        )}
      </Stack>
    </Modal>
  );
}

function countOf(
  c: { critical: number; high: number; medium: number; low: number; unknown: number },
  s: Severity,
) {
  return { CRITICAL: c.critical, HIGH: c.high, MEDIUM: c.medium, LOW: c.low, UNKNOWN: c.unknown }[
    s
  ];
}

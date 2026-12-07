// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Badge, Group, Text, Tooltip, UnstyledButton } from "@mantine/core";
import type { Image } from "../../api/queries";
import { scanKey, useScans } from "./context";

/** The newest scan of an image (#48): critical and high counts; opens its scans. */
export function ScanBadgeFor({ image }: { image: Image }) {
  const ctx = useScans();
  if (!ctx || !image.name) return null;
  const scan = ctx.latest.get(scanKey(image.namespace, image.name));
  const open = () => ctx.open(image);
  if (!scan) {
    return (
      <UnstyledButton onClick={open} aria-label={`Scans of ${image.name}`}>
        <Text size="xs" c="dimmed">
          not scanned
        </Text>
      </UnstyledButton>
    );
  }
  const outdated = scan.digest !== image.digest;
  const c = scan.counts;
  const label =
    scan.status === "failed"
      ? `Scan failed: ${scan.error ?? ""}`
      : `${c.critical} critical, ${c.high} high, ${c.medium} medium, ${c.low} low; ${c.fixable} fixable${outdated ? ". The image changed since this scan." : ""}`;
  return (
    <Tooltip label={label} multiline maw={360}>
      <UnstyledButton onClick={open} aria-label={`Scans of ${image.name}`}>
        {scan.status === "failed" ? (
          <Badge size="sm" variant="outline" color="gray">
            scan failed
          </Badge>
        ) : c.critical + c.high === 0 ? (
          <Badge size="sm" variant="light" color={outdated ? "gray" : "teal"}>
            no critical/high
          </Badge>
        ) : (
          <Group gap={4} wrap="nowrap" opacity={outdated ? 0.6 : 1}>
            {c.critical > 0 && (
              <Badge size="sm" color="red" variant="filled">
                {c.critical} C
              </Badge>
            )}
            {c.high > 0 && (
              <Badge size="sm" color="orange" variant="light">
                {c.high} H
              </Badge>
            )}
          </Group>
        )}
      </UnstyledButton>
    </Tooltip>
  );
}

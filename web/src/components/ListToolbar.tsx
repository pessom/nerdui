// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Group, SegmentedControl, TextInput } from "@mantine/core";
import { IconSearch } from "@tabler/icons-react";
import type { ReactNode } from "react";
import type { UsageFilter } from "../features/images/format";

/**
 * The row above a list table (#288): search and the All / Used / Unused filter on the left,
 * page-specific details (totals, column menu) on the right. Shared by Images and Volumes.
 */
export function ListToolbar({
  searchLabel,
  placeholder,
  search,
  onSearch,
  usageLabel,
  usage,
  onUsage,
  total,
  used,
  children,
}: {
  searchLabel: string;
  placeholder: string;
  search: string;
  onSearch: (value: string) => void;
  usageLabel: string;
  usage: UsageFilter;
  onUsage: (value: UsageFilter) => void;
  /** Items before the usage filter, and how many of them are used. */
  total: number;
  used: number;
  children?: ReactNode;
}) {
  return (
    <Group mb="sm" justify="space-between" wrap="wrap">
      <Group gap="sm" wrap="wrap">
        <TextInput
          aria-label={searchLabel}
          placeholder={placeholder}
          leftSection={<IconSearch size={16} />}
          value={search}
          onChange={(e) => onSearch(e.currentTarget.value)}
          w={280}
        />
        <SegmentedControl
          aria-label={usageLabel}
          value={usage}
          onChange={(v) => onUsage(v as UsageFilter)}
          data={[
            { value: "all", label: `All (${total})` },
            { value: "used", label: `Used (${used})` },
            { value: "unused", label: `Unused (${total - used})` },
          ]}
        />
      </Group>
      {children && (
        <Group gap="sm" wrap="wrap">
          {children}
        </Group>
      )}
    </Group>
  );
}

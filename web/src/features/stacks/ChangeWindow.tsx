// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Chip, Group, Stack, Switch, Text, TextInput } from "@mantine/core";
import { useState } from "react";
import type { components } from "../../api/schema";

type Window = components["schemas"]["GitWindow"];

const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

const fallback: Window = { days: [1, 2, 3, 4, 5], start: "22:00", end: "06:00" };

/** Edits the change window of a Git stack (#92, ADR-0074). */
export function ChangeWindow({
  value,
  saving,
  onSave,
}: {
  value?: Window;
  saving: boolean;
  onSave: (w?: Window) => void;
}) {
  const [draft, setDraft] = useState<Window>(value ?? fallback);
  const [shownFor, setShownFor] = useState(JSON.stringify(value ?? null));
  const key = JSON.stringify(value ?? null);
  if (key !== shownFor) {
    setShownFor(key);
    setDraft(value ?? fallback);
  }
  const changed = JSON.stringify(draft) !== JSON.stringify(value ?? null);
  return (
    <Stack gap={6}>
      <Switch
        label="Deploy only in a change window"
        description="Commits found outside it wait; deploying by hand is not limited."
        checked={!!value}
        disabled={saving}
        onChange={(e) => onSave(e.currentTarget.checked ? draft : undefined)}
      />
      {value && (
        <>
          <Chip.Group
            multiple
            value={draft.days.map(String)}
            onChange={(v) => setDraft({ ...draft, days: v.map(Number).sort() })}
          >
            <Group gap={4}>
              {days.map((d, i) => (
                <Chip key={d} value={String(i)} size="xs">
                  {d}
                </Chip>
              ))}
            </Group>
          </Chip.Group>
          <Group align="flex-end" gap="xs">
            <TextInput
              label="From"
              type="time"
              w={110}
              value={draft.start}
              onChange={(e) => setDraft({ ...draft, start: e.currentTarget.value })}
            />
            <TextInput
              label="To"
              type="time"
              w={110}
              value={draft.end}
              onChange={(e) => setDraft({ ...draft, end: e.currentTarget.value })}
            />
            <Button
              size="sm"
              variant="default"
              disabled={!changed || draft.days.length === 0}
              loading={saving}
              onClick={() => onSave(draft)}
            >
              Save window
            </Button>
          </Group>
          <Text size="xs" c="dimmed">
            In the server&apos;s time zone; a window ending before it starts runs past midnight.
          </Text>
        </>
      )}
    </Stack>
  );
}

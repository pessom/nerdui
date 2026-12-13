// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { waitFor } from "@testing-library/react";

/**
 * Options of Mantine's comboboxes by their text. Since Mantine 9.9 an option carries a value
 * attribute, and dom-accessibility-api then computes an empty accessible name for it, so
 * `*ByRole("option", { name })` no longer finds options.
 */
function options(name: string | RegExp): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>('[role="option"]')).filter((o) => {
    const text = (o.textContent ?? "").trim();
    return typeof name === "string" ? text === name : name.test(text);
  });
}

export function queryOption(name: string | RegExp): HTMLElement | null {
  return options(name)[0] ?? null;
}

export function getOption(name: string | RegExp): HTMLElement {
  const found = options(name);
  if (found.length !== 1)
    throw new Error(`expected one option ${String(name)}, found ${found.length}`);
  return found[0]!;
}

export function findOption(name: string | RegExp): Promise<HTMLElement> {
  return waitFor(() => getOption(name));
}

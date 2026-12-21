// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import type { components } from "../../api/client";

export type Permission = components["schemas"]["Permission"];
export type Access = "read" | "chosen" | "full";

/** The access and expiry of a new key, as the API takes them. */
export function keyOptions(access: Access, permissions: Permission[], expiry: string) {
  return {
    readOnly: access === "read",
    permissions: access === "chosen" ? permissions : undefined,
    expiresAt:
      expiry === "never"
        ? undefined
        : new Date(Date.now() + Number(expiry) * 86_400_000).toISOString(),
  };
}

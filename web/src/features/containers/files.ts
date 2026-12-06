// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { ApiError, getCsrfToken, type ErrorBody } from "../../api/client";
import { withBase } from "../../lib/base";

/** URL of a file action of a container (#21). */
export function containerFilesUrl(
  env: string,
  id: string,
  action: string,
  query: Record<string, string>,
) {
  const q = new URLSearchParams(query);
  return withBase(
    `/api/v1/environments/${encodeURIComponent(env)}/containers/${encodeURIComponent(id)}/files/${action}?${q.toString()}`,
  );
}

/** Writes files into a directory of a running container (#21). */
export async function uploadContainerFiles(
  env: string,
  namespace: string,
  id: string,
  dir: string,
  files: File[],
) {
  const form = new FormData();
  for (const f of files) form.append("file", f, f.name);
  const headers: Record<string, string> = {};
  const token = getCsrfToken();
  if (token) headers["X-CSRF-Token"] = token;
  const resp = await fetch(
    new Request(
      new URL(containerFilesUrl(env, id, "upload", { namespace, path: dir }), location.href),
      {
        method: "POST",
        body: form,
        headers,
        credentials: "same-origin",
      },
    ),
  );
  if (!resp.ok) {
    const body = (await resp.json().catch(() => undefined)) as Partial<ErrorBody> | undefined;
    throw new ApiError(
      resp.status,
      body?.error?.code ?? "unknown",
      body?.error?.message ?? `${resp.status} ${resp.statusText}`,
    );
  }
  return resp.json();
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

/** "https://index.docker.io/v1/" → "docker.io"; "https://reg.local:5000" → "reg.local:5000". */
export function registryHost(server: string): string {
  const s = server
    .trim()
    .replace(/^https?:\/\//, "")
    .replace(/\/.*$/, "");
  return /(^|\.)docker\.io$/.test(s) || s === "" ? "docker.io" : s;
}

/** The reference to pull: Docker Hub's without its registry and library/ prefix. */
export function imageReference(registry: string, repo: string, tag: string): string {
  const name = registry === "docker.io" ? repo.replace(/^library\//, "") : `${registry}/${repo}`;
  return tag ? `${name}:${tag}` : name;
}

export const browseKey = (env: string, ...parts: string[]) =>
  ["env", env, "registry-browse", ...parts] as const;

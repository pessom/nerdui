// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import type { Enrolment, Environment } from "../../api/queries";
import { basePath } from "../../lib/base";

/** The command that enrols a host, with this server's URL. */
export function joinCommand(en: Enrolment): string {
  const server = globalThis.location.origin + basePath;
  const fp = en.fingerprint ? ` --fingerprint ${en.fingerprint}` : "";
  return `sudo nerdui agent join ${server} --token ${en.token}${fp}`;
}

/** Status of an environment for badges: local hosts are always reachable here. */
export function agentState(e: Environment): { label: string; color: string } {
  const a = e.agent;
  if (!a) return { label: "this server", color: "gray" };
  if (!a.enrolled) return { label: "not enrolled", color: "yellow" };
  if (!a.online) return { label: "offline", color: "red" };
  if (!a.compatible) return { label: "incompatible", color: "orange" };
  return { label: "online", color: "teal" };
}

/**
 * The environment shown when none is chosen: the server's own when it has one, otherwise the
 * first remote one; undefined when there is none (a server without a local environment and
 * without agents, ADR-0062).
 */
export function defaultEnvironment(envs?: { id: string; kind: string }[]): string | undefined {
  return (envs?.find((e) => e.kind === "local") ?? envs?.[0])?.id;
}

// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { createContext, useContext } from "react";
import type { components } from "../../api/schema";
import type { Image } from "../../api/queries";

export type ImageScan = components["schemas"]["ImageScan"];
export type Finding = NonNullable<ImageScan["findings"]>[number];
export type Severity = Finding["severity"];

export const severities: Severity[] = ["CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"];

export const severityColor: Record<Severity, string> = {
  CRITICAL: "red",
  HIGH: "orange",
  MEDIUM: "yellow",
  LOW: "blue",
  UNKNOWN: "gray",
};

/** The newest scan of each image by "<namespace>/<name>", and how to open an image's scans. */
export type ScansContextValue = {
  latest: ReadonlyMap<string, ImageScan>;
  open: (image: Image) => void;
};

export const ScansContext = createContext<ScansContextValue | undefined>(undefined);

export const scanKey = (namespace: string, image: string) => `${namespace}/${image}`;

/** The newest scan of each image of a list, newest first. */
export function latestScans(list: ImageScan[]): Map<string, ImageScan> {
  const out = new Map<string, ImageScan>();
  for (const s of list) {
    const k = scanKey(s.namespace, s.image);
    if (!out.has(k)) out.set(k, s);
  }
  return out;
}

export function useScans() {
  return useContext(ScansContext);
}

export const scansKey = (env: string, ns: string) => ["env", env, "image-scans", ns] as const;

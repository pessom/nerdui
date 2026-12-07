// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { SilentWebSocket, fakeApi, json } from "../../test/server";
import { latestScans } from "./context";

const nginx = {
  namespace: "default",
  name: "docker.io/library/nginx:1.27",
  repository: "nginx",
  tag: "1.27",
  digest: "sha256:aaa",
  createdAt: "2027-03-01T10:00:00Z",
  platforms: ["linux/amd64"],
  size: 1000,
  contentSize: 500,
  containers: 1,
  labels: {},
};
const counts = { critical: 2, high: 1, medium: 0, low: 1, unknown: 0, fixable: 2 };
const scan = {
  id: 7,
  namespace: "default",
  image: nginx.name,
  digest: "sha256:aaa",
  scannedAt: "2027-03-02T10:00:00Z",
  status: "ok" as const,
  scanner: "trivy 0.76.2",
  counts,
};
const findings = [
  {
    id: "CVE-1",
    severity: "CRITICAL",
    package: "openssl",
    installed: "3.0",
    fixed: "3.1",
    target: "os",
  },
  { id: "CVE-2", severity: "CRITICAL", package: "zlib", installed: "1.2", target: "os" },
  { id: "CVE-3", severity: "HIGH", package: "curl", installed: "8", fixed: "8.1", target: "os" },
  { id: "CVE-4", severity: "LOW", package: "tar", installed: "1", target: "os" },
];

describe("scan helpers", () => {
  it("keeps the newest scan of each image", () => {
    const m = latestScans([scan, { ...scan, id: 6, counts: { ...counts, critical: 9 } }]);
    expect(m.get("default/" + nginx.name)?.id).toBe(7);
  });
});

/** Vulnerability scans of images (#48, ADR-0067). */
describe("image scans", () => {
  beforeEach(() => vi.stubGlobal("WebSocket", SilentWebSocket));
  afterEach(() => vi.unstubAllGlobals());

  it("shows counts in the list, opens findings with filters and scans again", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments/local/images": () =>
        json(200, { namespace: "default", images: [nginx] }),
      "GET /api/v1/environments/local/images/scans": () => json(200, { scans: [scan] }),
      "GET /api/v1/environments/local/images/scans/7": () => json(200, { ...scan, findings }),
      "POST /api/v1/environments/local/images/scan": () =>
        json(202, {
          job: {
            id: "j1",
            kind: "image.scan",
            title: "Scan",
            environment: "local",
            status: "running",
            startedAt: "2027-03-01T10:00:00Z",
          },
        }),
      "POST /api/v1/environments/local/images/scan-all": () =>
        json(202, {
          job: {
            id: "j2",
            kind: "images.scan",
            title: "Scan all",
            environment: "local",
            status: "running",
            startedAt: "2027-03-01T10:00:00Z",
          },
        }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/env/local/images");
    fireEvent.click(await screen.findByRole("button", { name: `Scans of ${nginx.name}` }));
    expect(screen.getByText("2 C")).toBeInTheDocument();

    const dialog = await screen.findByRole("dialog", { name: `Vulnerabilities of ${nginx.name}` });
    const table = await within(dialog).findByRole("table", { name: "Findings" });
    expect(within(table).getAllByRole("row")).toHaveLength(5);
    fireEvent.click(within(dialog).getByRole("switch", { name: "Fixable only" }));
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    fireEvent.change(within(dialog).getByLabelText("Search findings"), {
      target: { value: "curl" },
    });
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    expect(within(dialog).getByRole("link", { name: "CSV" })).toHaveAttribute(
      "href",
      expect.stringContaining("/images/scans/7/export?namespace=default&format=csv"),
    );

    fireEvent.click(within(dialog).getByRole("button", { name: "Scan now" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path.endsWith("/images/scan"))?.body).toEqual({
        image: nginx.name,
      }),
    );
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "Scan all" }));
    await waitFor(() => expect(calls.some((c) => c.path.endsWith("/images/scan-all"))).toBe(true));
  });
});

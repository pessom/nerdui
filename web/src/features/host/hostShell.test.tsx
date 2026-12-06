// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { SilentWebSocket, envStatus, fakeApi, json, viewerSession } from "../../test/server";

/** A root shell on the host (#67, ADR-0065). */
describe("host shell", () => {
  beforeEach(() => vi.stubGlobal("WebSocket", SilentWebSocket));
  afterEach(() => vi.unstubAllGlobals());

  it("explains how to turn it on", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments/local": () =>
        json(200, {
          ...envStatus,
          features: { exec: true, metricsHistory: false, hostShell: false },
        }),
    });
    renderApp("/env/local/host-shell");
    expect(await screen.findByText("The host shell is off on this host")).toBeInTheDocument();
    expect(screen.getByText("--enable-host-shell")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect" })).not.toBeInTheDocument();
  });

  it("warns before a root shell where it is on", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments/local": () =>
        json(200, {
          ...envStatus,
          features: { exec: true, metricsHistory: false, hostShell: true },
        }),
    });
    renderApp("/env/local/host-shell");
    expect(await screen.findByText("A root shell on the host")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Connect" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Host shell" })).toBeInTheDocument();
  });

  it("is not offered without host:exec", async () => {
    fakeApi({ ...signedIn, "GET /api/v1/auth/me": () => json(200, viewerSession) });
    renderApp("/env/local");
    await screen.findByRole("link", { name: "Overview" });
    expect(screen.queryByRole("link", { name: "Host shell" })).not.toBeInTheDocument();
  });
});

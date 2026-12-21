// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";

const request = {
  userCode: "BCDF-GHJK",
  client: "nerduictl",
  host: "laptop",
  clientIp: "10.0.0.5",
  createdAt: "2027-03-01T10:00:00Z",
  expiresAt: "2027-03-01T10:10:00Z",
};

describe("device sign-in", () => {
  it("asks for the code, shows the client and approves with the chosen access", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/auth/device/BCDF-GHJK": () => json(200, request),
      "POST /api/v1/auth/device/BCDF-GHJK/approve": () =>
        json(201, {
          id: 9,
          name: "nerduictl on laptop",
          prefix: "nerdui_Abc123",
          readOnly: true,
          createdAt: "2027-03-01T10:01:00Z",
        }),
    });
    renderApp("/device");

    fireEvent.change(await screen.findByLabelText("Code"), { target: { value: "bcdf-ghjk" } });
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    expect(await screen.findByText("BCDF-GHJK")).toBeInTheDocument();
    expect(screen.getByText(/From 10\.0\.0\.5/)).toBeInTheDocument();

    fireEvent.click(screen.getByLabelText(/Read-only/));
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect(await screen.findByText("Signed in")).toBeInTheDocument();
    const body = calls.find((c) => c.path.endsWith("/approve"))?.body as {
      readOnly: boolean;
      expiresAt?: string;
    };
    expect(body.readOnly).toBe(true);
    expect(body.expiresAt).toBeTruthy();
  });

  it("refuses a sign-in", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/auth/device/BCDF-GHJK": () => json(200, request),
      "POST /api/v1/auth/device/BCDF-GHJK/deny": () => new Response(null, { status: 204 }),
    });
    renderApp("/device?code=BCDF-GHJK");
    fireEvent.click(await screen.findByRole("button", { name: "Refuse" }));
    expect(await screen.findByText("Refused")).toBeInTheDocument();
    expect(calls.some((c) => c.path.endsWith("/deny"))).toBe(true);
  });

  it("reports unknown codes", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/auth/device/ZZZZ-ZZZZ": () =>
        json(404, { error: { code: "not_found", message: "unknown or expired code" } }),
    });
    renderApp("/device?code=ZZZZ-ZZZZ");
    expect(await screen.findByText("Unknown code")).toBeInTheDocument();
  });
});

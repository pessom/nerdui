// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { findOption } from "../../test/options";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";
import { parsePatterns } from "./patterns";

describe("allowed images", () => {
  it("parses one pattern per line or comma", () => {
    expect(parsePatterns(" nginx \n\nghcr.io/acme, quay.io ")).toEqual([
      "nginx",
      "ghcr.io/acme",
      "quay.io",
    ]);
  });

  it("saves the global list and an environment's own (#95)", async () => {
    let policy = {
      global: { allowedImages: ["docker.io/library/nginx"], forbidPrivileged: false },
      environments: [] as {
        environment: string;
        allowedImages: string[];
        forbidPrivileged: boolean;
      }[],
    };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/deploy-policy": () => json(200, policy),
      "PUT /api/v1/deploy-policy": (c) => {
        policy = { ...policy, global: c.body as typeof policy.global };
        return json(200, policy.global);
      },
      "PUT /api/v1/deploy-policy/environments/edge": (c) => {
        const o = {
          environment: "edge",
          ...(c.body as { allowedImages: string[]; forbidPrivileged: boolean }),
        };
        policy = { ...policy, environments: [o] };
        return json(200, o);
      },
      "DELETE /api/v1/deploy-policy/environments/edge": () => {
        policy = { ...policy, environments: [] };
        return new Response(null, { status: 204 });
      },
      "GET /api/v1/environments": () =>
        json(200, {
          environments: [
            {
              id: "local",
              name: "Local host",
              kind: "local",
              defaultNamespace: "default",
              tags: [],
            },
            { id: "edge", name: "Edge", kind: "agent", defaultNamespace: "default", tags: [] },
          ],
        }),
    });
    renderApp("/settings");
    const card = await screen.findByRole("region", { name: "Deploy policy" });
    const global = await within(card).findByLabelText("Allowed images on every environment");
    expect(global).toHaveValue("docker.io/library/nginx");
    fireEvent.change(global, { target: { value: "nginx\nghcr.io/acme" } });
    fireEvent.click(
      within(card).getByLabelText(
        "Refuse options that give power over the host on every environment",
      ),
    );
    fireEvent.click(within(card).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(
        calls.find((c) => c.method === "PUT" && c.path === "/api/v1/deploy-policy")?.body,
      ).toEqual({
        allowedImages: ["nginx", "ghcr.io/acme"],
        forbidPrivileged: true,
      }),
    );

    fireEvent.click(within(card).getByRole("button", { name: "Set for one environment" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByLabelText("Environment", { selector: "input" }));
    fireEvent.click(await findOption("Edge"));
    fireEvent.change(within(dialog).getByLabelText("Allowed images"), {
      target: { value: "registry.example.com" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path === "/api/v1/deploy-policy/environments/edge")?.body).toEqual(
        { allowedImages: ["registry.example.com"], forbidPrivileged: false },
      ),
    );
    const row = await within(card).findByRole("row", { name: /Edge/ });
    expect(row).toHaveTextContent("registry.example.com");
    fireEvent.click(within(row).getByRole("button", { name: "Use the global policy on edge" }));
    await waitFor(() =>
      expect(within(card).queryByRole("row", { name: /Edge/ })).not.toBeInTheDocument(),
    );
  });
});

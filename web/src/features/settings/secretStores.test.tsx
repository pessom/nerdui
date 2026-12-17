// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";

const vault = {
  id: 1,
  name: "vault",
  kind: "vault",
  settings: { address: "https://vault.example:8200", kvVersion: 2, auth: "token" },
  environments: [],
  hasCredentials: true,
  createdBy: "admin",
  createdAt: "2027-03-01T10:00:00Z",
  updatedAt: "2027-03-01T10:00:00Z",
};

/** Secret stores (#36). */
describe("secret stores", () => {
  it("adds a Vault store, keeps its token on edit and checks it", async () => {
    let stores: (typeof vault)[] = [];
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/secret-stores": () => json(200, { stores }),
      "POST /api/v1/secret-stores": () => {
        stores = [vault];
        return json(201, vault);
      },
      "PUT /api/v1/secret-stores/1": () => json(200, vault),
      "POST /api/v1/secret-stores/1/check": () =>
        json(200, { ok: false, error: "secret store vault, app: not found in Vault" }),
      "GET /api/v1/environments": () => json(200, { environments: [] }),
    });
    renderApp("/settings");
    const card = await screen.findByRole("region", { name: "Secret stores" });
    fireEvent.click(within(card).getByRole("button", { name: "Add a secret store" }));
    let dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/^Name\b/), { target: { value: "vault" } });
    fireEvent.change(within(dialog).getByLabelText(/^Address/), {
      target: { value: "https://vault.example:8200" },
    });
    fireEvent.change(within(dialog).getByLabelText("Token", { selector: "input[type=password]" }), {
      target: { value: "hvs.x" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(
        calls.find((c) => c.method === "POST" && c.path === "/api/v1/secret-stores")?.body,
      ).toMatchObject({
        name: "vault",
        kind: "vault",
        settings: { address: "https://vault.example:8200" },
        credentials: { token: "hvs.x" },
      }),
    );

    // Editing without a new token keeps the stored one.
    fireEvent.click(await within(card).findByRole("button", { name: "Edit vault" }));
    dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      const put = calls.find((c) => c.method === "PUT");
      expect(put?.body).toBeDefined();
      expect(put?.body).not.toHaveProperty("credentials");
    });

    fireEvent.click(within(card).getByRole("button", { name: "Check vault" }));
    dialog = await screen.findByRole("dialog", { name: "Check vault" });
    fireEvent.change(within(dialog).getByLabelText(/^Reference/), {
      target: { value: "secret://vault/app#x" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Check" }));
    expect(await within(dialog).findByText(/not found in Vault/)).toBeInTheDocument();
  });
});

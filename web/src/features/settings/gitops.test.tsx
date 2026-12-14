// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";

const plan = {
  commit: {
    hash: "abc1234def",
    message: "bump nginx",
    author: "ops",
    date: "2027-03-01T10:00:00Z",
  },
  checkedAt: "2027-03-01T10:00:00Z",
  changes: [
    {
      environment: "local",
      stack: "web",
      action: "update",
      details: ["update compose.yaml"],
      missingSecrets: ["TOKEN"],
    },
    { environment: "local", stack: "old", action: "extra", details: ["not in the repository"] },
  ],
  unavailable: ["edge"],
  unknown: [],
  notInRepository: [],
};

/** Stacks as code (#40). */
describe("stacks as code", () => {
  it("saves the repository, compares and applies the checked commit", async () => {
    let settings = { repoUrl: "", branch: "", path: "", pollInterval: 0 };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/gitops": () => json(200, { settings }),
      "PUT /api/v1/gitops": (c) => {
        settings = { ...settings, ...(c.body as object), branch: "main" };
        return json(200, { settings });
      },
      "GET /api/v1/git/credentials": () => json(200, { credentials: [] }),
      "POST /api/v1/gitops/check": () => json(200, plan),
      "POST /api/v1/gitops/apply": () =>
        json(202, {
          job: {
            id: "j9",
            kind: "gitops.apply",
            title: "Apply",
            environment: "",
            status: "running",
            startedAt: "2027-03-01T10:00:00Z",
          },
        }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/settings");
    const card = await screen.findByRole("region", { name: "Stacks as code" });
    fireEvent.change(await within(card).findByLabelText("Repository"), {
      target: { value: "https://git.example/ops/stacks.git" },
    });
    fireEvent.change(within(card).getByLabelText("Directory"), { target: { value: "hosts" } });
    fireEvent.click(within(card).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PUT")?.body).toMatchObject({
        repoUrl: "https://git.example/ops/stacks.git",
        path: "hosts",
      }),
    );
    fireEvent.click(await within(card).findByRole("button", { name: "Compare now" }));
    const table = await within(card).findByRole("table", { name: "Differences" });
    expect(within(table).getByText("set secrets on the host: TOKEN")).toBeInTheDocument();
    expect(within(card).getByText(/Not compared \(offline\): edge/)).toBeInTheDocument();
    fireEvent.click(within(card).getByLabelText(/Remove stacks the repository does not have/));
    fireEvent.click(within(card).getByRole("button", { name: "Apply abc1234" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path === "/api/v1/gitops/apply")?.body).toEqual({
        commit: "abc1234def",
        deploy: true,
        removeExtra: true,
      }),
    );
  });
});

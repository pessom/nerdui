// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";

const release = {
  id: 3,
  name: "release",
  description: "Build, then deploy",
  owner: "admin",
  createdAt: "2027-03-01T10:00:00Z",
  updatedAt: "2027-03-01T10:00:00Z",
  lastRunAt: "2027-03-01T11:00:00Z",
  lastStatus: "failed",
  lastJob: "j9",
  stages: [
    {
      name: "Deploy",
      steps: [{ kind: "stack", environment: "local", target: "web-*", action: "redeploy" }],
    },
  ],
};

const groups = {
  "GET /api/v1/environment-groups": () =>
    json(200, { groups: [{ id: 7, name: "Edge", kind: "static", environments: [], members: [] }] }),
};

describe("procedures", () => {
  it("lists procedures and runs one", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      ...groups,
      "GET /api/v1/procedures": () => json(200, { procedures: [release] }),
      "POST /api/v1/procedures/3/run": () =>
        json(202, { job: { id: "j10", status: "running", kind: "procedure.run" } }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/procedures");
    const row = (await screen.findByText("release")).closest("tr")!;
    expect(within(row).getByText("1 / 1 steps")).toBeInTheDocument();
    expect(within(row).getByText("failed")).toBeInTheDocument();
    fireEvent.click(within(row).getByRole("button", { name: "Run release" }));
    await waitFor(() =>
      expect(calls.some((c) => c.method === "POST" && c.path.endsWith("/procedures/3/run"))).toBe(
        true,
      ),
    );
  });

  it("creates a procedure with stages and steps", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      ...groups,
      "GET /api/v1/procedures": () => json(200, { procedures: [] }),
      "POST /api/v1/procedures": (c) => json(201, { ...release, ...(c.body as object), id: 4 }),
    });
    renderApp("/procedures");
    fireEvent.click(await screen.findByRole("button", { name: "New procedure" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/^Name( \*)?$/), {
      target: { value: "nightly" },
    });
    fireEvent.change(within(dialog).getByLabelText(/^Stack/), { target: { value: "web-*" } });

    // A second stage that notifies.
    fireEvent.click(within(dialog).getByRole("button", { name: "Add stage" }));
    const stage2 = within(dialog).getByLabelText("Stage 2");
    fireEvent.change(within(stage2).getByLabelText("Name of stage 2"), {
      target: { value: "Tell" },
    });
    // Each step has a kind list: choose in this step's.
    const kind = within(stage2).getByLabelText("Step 2.1: kind");
    fireEvent.click(kind);
    const listbox = await waitFor(() => {
      const el = document.getElementById(kind.getAttribute("aria-controls") ?? "");
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.click(within(listbox).getByText("Notify"));
    fireEvent.change(within(stage2).getByLabelText(/^Title/), { target: { value: "Done" } });

    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const body = calls.find((c) => c.method === "POST" && c.path === "/api/v1/procedures")
      ?.body as {
      name: string;
      stages: { name: string; steps: Record<string, unknown>[] }[];
    };
    expect(body.name).toBe("nightly");
    expect(body.stages[0]!.steps[0]).toMatchObject({
      kind: "stack",
      environment: "local",
      target: "web-*",
      action: "redeploy",
    });
    expect(body.stages[1]!.name).toBe("Tell");
    expect(body.stages[1]!.steps[0]).toEqual({ kind: "notify", title: "Done", severity: "info" });
  });

  it("shows why a procedure cannot be saved", async () => {
    fakeApi({
      ...signedIn,
      ...groups,
      "GET /api/v1/procedures": () => json(200, { procedures: [release] }),
      "PUT /api/v1/procedures/3": () =>
        json(403, {
          error: { code: "forbidden", message: "you may not stacks:deploy, which the steps need" },
        }),
    });
    renderApp("/procedures");
    fireEvent.click(await screen.findByRole("button", { name: "Edit release" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText(/^Stack/)).toHaveValue("web-*");
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByText(/may not stacks:deploy/)).toBeInTheDocument();
  });

  it("adds a script step with the script editor", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      ...groups,
      "GET /api/v1/procedures": () => json(200, { procedures: [] }),
      "POST /api/v1/procedures": (c) => json(201, { ...release, ...(c.body as object), id: 5 }),
    });
    renderApp("/procedures");
    fireEvent.click(await screen.findByRole("button", { name: "New procedure" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText(/^Name( \*)?$/), { target: { value: "ops" } });
    const kind = within(dialog).getByLabelText("Step 1.1: kind");
    fireEvent.click(kind);
    const listbox = await waitFor(() => {
      const el = document.getElementById(kind.getAttribute("aria-controls") ?? "");
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.click(within(listbox).getByText("Script (JavaScript)"));
    const editor = await within(dialog).findByRole("textbox", { name: "Step 1.1: script" });
    expect(editor.textContent).toContain('nerdui.get("environments/local/stacks")');
    expect(within(dialog).queryByLabelText("Environment")).not.toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const body = calls.find((c) => c.method === "POST" && c.path === "/api/v1/procedures")
      ?.body as { stages: { steps: { kind: string; script: string; environment?: string }[] }[] };
    const step = body.stages[0]!.steps[0]!;
    expect(step.kind).toBe("script");
    expect(step.script).toContain("nerdui.run(");
    expect(step.environment).toBeUndefined();
  });
});

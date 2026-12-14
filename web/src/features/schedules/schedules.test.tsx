// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";
import { describeCron, describeTask, formatSeconds, type Schedule } from "./kinds";
import { findOption } from "../../test/options";

const prune: Schedule = {
  id: 1,
  name: "Weekly prune",
  kind: "prune",
  environment: "local",
  namespace: "default",
  options: { images: true, allImages: true, containers: true },
  cron: "0 4 * * 0",
  enabled: true,
  createdAt: "2027-03-01T10:00:00Z",
  updatedAt: "2027-03-01T10:00:00Z",
  nextRunAt: "2027-03-07T04:00:00Z",
  lastRunAt: "2027-02-28T04:00:00Z",
  lastStatus: "failed",
  lastMessage: "read-only mode",
};

describe("schedule helpers", () => {
  it("describes cron expressions and tasks", () => {
    expect(describeCron("0 3 * * *")).toBe("At 03:00");
    expect(describeCron("@daily")).toBe("At 00:00");
    expect(describeCron("@every 6h")).toBe("Every 6h");
    expect(describeCron("every day")).toBeUndefined();
    expect(describeTask(prune)).toBe("stopped containers, unused images in local / default");
    expect(formatSeconds(300)).toBe("5 minutes");
    expect(formatSeconds(86400)).toBe("1 day");
  });
});

describe("schedules page", () => {
  it("lists, creates and runs schedules", async () => {
    let list: Schedule[] = [prune];
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/schedules": () => json(200, { schedules: list }),
      "GET /api/v1/environments": () =>
        json(200, { environments: [{ id: "local", name: "Local", kind: "local" }] }),
      "GET /api/v1/environments/local/stacks": () =>
        json(200, {
          namespace: "default",
          stacks: [
            {
              name: "demo",
              status: "running",
              services: [],
              containers: 0,
              running: 0,
              git: {
                pollInterval: 300,
                autoUpdate: "notify",
                url: "x",
                ref: "",
                fullRef: "",
                composePath: "",
                commit: { hash: "a", message: "" },
                pulledAt: "2027-03-01T10:00:00Z",
                webhook: false,
              },
            },
          ],
        }),
      "POST /api/v1/schedules": (c) => {
        const s = {
          ...prune,
          ...(c.body as object),
          id: 2,
          lastRunAt: undefined,
          lastStatus: "",
        } as Schedule;
        list = [...list, s];
        return json(201, s);
      },
      "POST /api/v1/schedules/1/run": () =>
        json(202, {
          job: {
            id: "j1",
            kind: "system.prune",
            title: "Prune",
            environment: "local",
            status: "running",
            startedAt: "2027-03-01T10:00:00Z",
          },
        }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/schedules");
    const table = await screen.findByRole("table", { name: "Schedules" });
    expect(within(table).getByText("Weekly prune")).toBeInTheDocument();
    expect(within(table).getByText("At 04:00, only on Sunday")).toBeInTheDocument();
    expect(within(table).getByText("failed")).toBeInTheDocument();
    const git = screen.getByRole("region", { name: "Git polling" });
    expect(await within(git).findByText("every 5 minutes")).toBeInTheDocument();

    fireEvent.click(within(table).getByRole("button", { name: "Actions for Weekly prune" }));
    const menu = await screen.findByRole("menu", { hidden: true });
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Run now", hidden: true }));
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/schedules/1/run")).toBe(true));

    fireEvent.click(screen.getByRole("button", { name: "New schedule" }));
    const dialog = await screen.findByRole("dialog", { name: "New schedule" });
    fireEvent.change(within(dialog).getByLabelText(/^Name\W*$/), { target: { value: "Nightly" } });
    fireEvent.change(within(dialog).getByLabelText(/^Cron\W*$/), { target: { value: "bad" } });
    expect(await within(dialog).findByText("Not a valid cron expression")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText(/^Cron\W*$/), {
      target: { value: "30 2 * * *" },
    });
    expect(within(dialog).getByText("At 02:30")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(
        calls.find((c) => c.method === "POST" && c.path === "/api/v1/schedules")?.body,
      ).toMatchObject({
        name: "Nightly",
        kind: "prune",
        environment: "local",
        namespace: "default",
        cron: "30 2 * * *",
        options: { images: true },
      }),
    );
    expect(await within(table).findByText("Nightly")).toBeInTheDocument();
  });

  it("lists remote schedules and sends their requests to the agent's environment", async () => {
    const remote: Schedule = { ...prune, id: 1, name: "Edge prune", environment: "edge" };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/schedules": () =>
        json(200, {
          schedules: [prune, remote],
          unavailable: [{ environment: "web-1", error: "the agent is not connected" }],
        }),
      "GET /api/v1/environments": () => json(200, { environments: [] }),
      "GET /api/v1/environments/local/stacks": () =>
        json(200, { namespace: "default", stacks: [] }),
      "DELETE /api/v1/schedules/1": () => new Response(null, { status: 204 }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/schedules");
    const table = await screen.findByRole("table", { name: "Schedules" });
    // Both have ID 1: they live in different environments.
    expect(within(table).getByText("Weekly prune")).toBeInTheDocument();
    expect(within(table).getByText("Edge prune")).toBeInTheDocument();
    expect(screen.getByText("Schedules of web-1 are not shown")).toBeInTheDocument();
    expect(screen.getByText("the agent is not connected")).toBeInTheDocument();

    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    fireEvent.click(within(table).getByRole("button", { name: "Actions for Edge prune" }));
    const menu = await screen.findByRole("menu", { hidden: true });
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Delete", hidden: true }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "DELETE")?.query.get("environment")).toBe("edge"),
    );
    confirm.mockRestore();
  });
  it("schedules a script on the host and shows the saved output of its runs (#105)", async () => {
    const script: Schedule = {
      ...prune,
      id: 3,
      name: "Disk report",
      kind: "host.script",
      namespace: undefined,
      target: "df -h /\necho done",
      options: { timeout: 600 },
    };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/schedules": () => json(200, { schedules: [script] }),
      "GET /api/v1/environments": () =>
        json(200, { environments: [{ id: "local", name: "Local", kind: "local" }] }),
      "GET /api/v1/environments/local/stacks": () =>
        json(200, { namespace: "default", stacks: [] }),
      "GET /api/v1/schedules/3/runs": () =>
        json(200, {
          runs: [
            {
              id: 9,
              trigger: "schedule",
              startedAt: "2027-03-01T03:00:00Z",
              status: "succeeded",
              output: "/dev/sda1 50G\ndone\n",
            },
          ],
        }),
      "POST /api/v1/schedules": (c) => json(201, { ...script, ...(c.body as object), id: 4 }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/schedules");
    const table = await screen.findByRole("table", { name: "Schedules" });
    expect(within(table).getByText("df -h / on local")).toBeInTheDocument();

    fireEvent.click(within(table).getByRole("button", { name: "Actions for Disk report" }));
    const menu = await screen.findByRole("menu", { hidden: true });
    fireEvent.click(within(menu).getByRole("menuitem", { name: "History", hidden: true }));
    const runs = await screen.findByRole("dialog", { name: "Runs of Disk report" });
    fireEvent.click(await within(runs).findByRole("button", { name: "Log" }));
    expect(within(runs).getByLabelText("Saved output")).toHaveTextContent("/dev/sda1 50G");
    fireEvent.keyDown(runs, { key: "Escape" });
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "Runs of Disk report" })).not.toBeInTheDocument(),
    );

    fireEvent.click(screen.getByRole("button", { name: "New schedule" }));
    const dialog = await screen.findByRole("dialog", { name: "New schedule" });
    fireEvent.change(within(dialog).getByLabelText(/^Name\W*$/), { target: { value: "Uptime" } });
    fireEvent.click(within(dialog).getByLabelText("Task", { selector: "input" }));
    fireEvent.click(await findOption("Script on the host"));
    fireEvent.change(await within(dialog).findByLabelText(/^Script/), {
      target: { value: "uptime" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({
        name: "Uptime",
        kind: "host.script",
        environment: "local",
        target: "uptime",
      }),
    );
  });
  it("schedules backups of nerdui to a backup target (#109)", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/schedules": () => json(200, { schedules: [] }),
      "GET /api/v1/environments": () =>
        json(200, { environments: [{ id: "local", name: "Local", kind: "local" }] }),
      "GET /api/v1/environments/local/stacks": () =>
        json(200, { namespace: "default", stacks: [] }),
      "GET /api/v1/backup-targets": () =>
        json(200, {
          targets: [{ id: 4, name: "S3 offsite", kind: "s3", createdAt: "", updatedAt: "" }],
        }),
      "POST /api/v1/schedules": (c) => json(201, { ...prune, ...(c.body as object), id: 5 }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/schedules");
    fireEvent.click(await screen.findByRole("button", { name: "New schedule" }));
    const dialog = await screen.findByRole("dialog", { name: "New schedule" });
    fireEvent.change(within(dialog).getByLabelText(/^Name\W*$/), { target: { value: "Offsite" } });
    fireEvent.click(within(dialog).getByLabelText("Task", { selector: "input" }));
    fireEvent.click(await findOption("Backup of nerdui"));
    fireEvent.click(await within(dialog).findByText("A backup target (S3…)"));
    fireEvent.click(await within(dialog).findByLabelText(/^Backup target/, { selector: "input" }));
    fireEvent.click(await findOption("S3 offsite"));
    fireEvent.change(within(dialog).getByLabelText(/^Backup password/), {
      target: { value: "correct horse battery" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({
        kind: "backup",
        options: { targetId: 4 },
        password: "correct horse battery",
      }),
    );
  });
  it("schedules backups of stacks to Git (#41)", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/schedules": () => json(200, { schedules: [] }),
      "GET /api/v1/environments": () =>
        json(200, { environments: [{ id: "local", name: "Local", kind: "local" }] }),
      "GET /api/v1/environments/local/stacks": () =>
        json(200, { namespace: "default", stacks: [] }),
      "GET /api/v1/git/credentials": () =>
        json(200, {
          credentials: [{ id: 3, name: "ops token", kind: "token", createdAt: "", updatedAt: "" }],
        }),
      "POST /api/v1/schedules": (c) => json(201, { ...prune, ...(c.body as object), id: 6 }),
      "GET /api/v1/jobs": () => json(200, { jobs: [] }),
    });
    renderApp("/schedules");
    fireEvent.click(await screen.findByRole("button", { name: "New schedule" }));
    const dialog = await screen.findByRole("dialog", { name: "New schedule" });
    fireEvent.change(within(dialog).getByLabelText(/^Name\W*$/), { target: { value: "Config" } });
    fireEvent.click(within(dialog).getByLabelText("Task", { selector: "input" }));
    fireEvent.click(await findOption("Back up stacks to Git"));
    fireEvent.change(await within(dialog).findByLabelText(/^Repository/), {
      target: { value: "https://git.example/ops/config.git" },
    });
    fireEvent.change(within(dialog).getByLabelText(/^Directory/), { target: { value: "hosts" } });
    fireEvent.click(within(dialog).getByLabelText("Credential", { selector: "input" }));
    fireEvent.click(await findOption("ops token"));
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toMatchObject({
        kind: "stacks.git-backup",
        environment: "",
        options: {
          repoUrl: "https://git.example/ops/config.git",
          repoPath: "hosts",
          credentialId: 3,
        },
      }),
    );
  });
});

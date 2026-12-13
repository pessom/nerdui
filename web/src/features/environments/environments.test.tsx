// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { SilentWebSocket, envStatus, fakeApi, json, viewerSession } from "../../test/server";

const local = {
  id: "local",
  name: "Local host",
  kind: "local",
  defaultNamespace: "default",
  tags: ["prod"],
};
const edge = {
  id: "edge",
  name: "Edge host",
  kind: "agent",
  defaultNamespace: "default",
  tags: [] as string[],
  agent: {
    enrolled: true,
    online: false,
    compatible: false,
    version: "0.4.0",
    lastSeenAt: "2027-03-01T10:00:00Z",
  },
};
const enrolment = {
  token: "tok-123",
  expiresAt: "2027-03-01T11:00:00Z",
  fingerprint: "AB:CD",
};

/** Remote environments (#69, #70, ADR-0062). */
describe("environments", () => {
  beforeEach(() => {
    vi.stubGlobal("WebSocket", SilentWebSocket);
    localStorage.clear();
  });
  afterEach(() => vi.unstubAllGlobals());

  it("lists environments, adds one and shows its enrolment command", async () => {
    let list = [local, edge];
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: list }),
      "POST /api/v1/environments": (c) => {
        const body = c.body as { id: string; name: string };
        const created = {
          ...edge,
          ...body,
          agent: { enrolled: false, online: false, compatible: false },
        };
        list = [...list, created];
        return json(201, { environment: created, enrolment });
      },
      "POST /api/v1/environments/edge/enrolment": () =>
        json(201, { ...enrolment, token: "tok-new" }),
      "DELETE /api/v1/environments/edge": () => new Response(null, { status: 204 }),
    });
    renderApp("/environments");

    const table = await screen.findByRole("table");
    const edgeRow = within(table).getByText("Edge host").closest("tr")!;
    expect(within(edgeRow).getByText("offline")).toBeInTheDocument();
    expect(within(edgeRow).getByText("0.4.0")).toBeInTheDocument();
    const localRow = within(table).getByText("Local host").closest("tr")!;
    expect(within(localRow).getByText("this server")).toBeInTheDocument();
    expect(within(localRow).queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add environment" }));
    const dialog = await screen.findByRole("dialog", { name: "Add environment" });
    fireEvent.change(within(dialog).getByLabelText(/^ID/), { target: { value: "web-1" } });
    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: "Web 1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    await waitFor(() =>
      expect(
        calls.find((c) => c.method === "POST" && c.path === "/api/v1/environments")?.body,
      ).toEqual({
        id: "web-1",
        name: "Web 1",
        defaultNamespace: "",
      }),
    );
    const enrol = await screen.findByRole("dialog", { name: "Enrol Web 1" });
    expect(
      within(enrol).getByText(
        `sudo nerdui agent join ${location.origin} --token tok-123 --fingerprint AB:CD`,
      ),
    ).toBeInTheDocument();
    fireEvent.click(within(enrol).getByRole("button", { name: "Done" }));
    expect(await within(table).findByText("not enrolled")).toBeInTheDocument();

    // A new token for an existing environment.
    fireEvent.click(within(edgeRow).getByRole("button", { name: "New token for Edge host" }));
    const again = await screen.findByRole("dialog", { name: "Enrol Edge host" });
    expect(within(again).getByText(/--token tok-new/)).toBeInTheDocument();
    fireEvent.click(within(again).getByRole("button", { name: "Done" }));

    fireEvent.click(within(edgeRow).getByRole("button", { name: "Remove Edge host" }));
    const confirm = await screen.findByRole("dialog", { name: "Remove Edge host?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(calls.some((c) => c.method === "DELETE")).toBe(true));
  });

  it("shows why a remote environment is unavailable instead of its pages", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [local, edge] }),
      "GET /api/v1/environments/edge": () =>
        json(200, {
          ...edge,
          status: "unavailable",
          error: "the agent is not connected",
          features: { exec: true, metricsHistory: false },
        }),
      "GET /api/v1/environments/edge/namespaces": () =>
        json(503, { error: { code: "unavailable", message: "offline" } }),
      "GET /api/v1/environments/local": () => json(200, envStatus),
    });
    renderApp("/env/edge/containers");
    expect(await screen.findByText("Edge host is unavailable")).toBeInTheDocument();
    expect(screen.getByText("the agent is not connected")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Containers" })).not.toBeInTheDocument();
    // The selector tells offline environments apart.
    fireEvent.click(screen.getByLabelText("Environment", { selector: "input" }));
    expect(
      await screen.findByRole("option", { name: "Edge host (offline)", hidden: true }),
    ).toBeInTheDocument();
  });

  it("is hidden from users who cannot manage environments", async () => {
    fakeApi({ ...signedIn, "GET /api/v1/auth/me": () => json(200, viewerSession) });
    renderApp("/env/local");
    await screen.findByRole("link", { name: "Overview" });
    expect(screen.queryByRole("link", { name: "Environments" })).not.toBeInTheDocument();
  });

  it("shows a remote host's own settings, kept by its agent", async () => {
    const online = { ...edge, agent: { ...edge.agent, online: true, compatible: true } };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [local, online] }),
      "GET /api/v1/environments/edge": () => json(200, { ...envStatus, ...online }),
      "GET /api/v1/environments/local": () => json(200, envStatus),
      "GET /api/v1/variables": () => json(200, { variables: [] }),
      "GET /api/v1/backup-targets": () => json(200, { targets: [] }),
      "GET /api/v1/webhooks": () => json(200, { webhooks: [] }),
      "GET /api/v1/git/credentials": () => json(200, { credentials: [] }),
      "GET /api/v1/git/known-hosts": () => json(200, { hosts: [] }),
      "GET /api/v1/settings/host-alerts": () =>
        json(200, {
          cpu: { enabled: false, percent: 90, minutes: 5 },
          memory: { enabled: false, percent: 90, minutes: 5 },
          disk: { enabled: false, percent: 90 },
        }),
    });
    renderApp("/env/edge/settings");
    expect(await screen.findByText("Settings of this host")).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Global variables" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Notifications" })).not.toBeInTheDocument();
    await waitFor(() => {
      for (const p of [
        "/api/v1/variables",
        "/api/v1/backup-targets",
        "/api/v1/settings/host-alerts",
        "/api/v1/webhooks",
        "/api/v1/git/credentials",
        "/api/v1/git/known-hosts",
      ])
        expect(calls.find((c) => c.path === p)?.query.get("environment")).toBe("edge");
    });
  });

  it("starts at an agent's environment on a server without a local one", async () => {
    const online = { ...edge, agent: { ...edge.agent, online: true, compatible: true } };
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [online] }),
      "GET /api/v1/environments/edge": () => json(200, { ...envStatus, ...online }),
    });
    const { router } = renderApp("/");
    await waitFor(() => expect(router.state.location.pathname).toBe("/env/edge"));
    expect(await screen.findByRole("link", { name: "Server settings" })).toHaveAttribute(
      "href",
      "/settings",
    );
  });

  it("starts at the Environments page when there is no environment yet", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [] }),
    });
    renderApp("/");
    expect(await screen.findByRole("button", { name: "Add environment" })).toBeInTheDocument();
    // Pages of an environment are not offered.
    expect(screen.queryByRole("link", { name: "Containers" })).not.toBeInTheDocument();
  });
  it("tags environments and groups them (#103)", async () => {
    let list = [local, edge];
    const groups = [
      {
        id: 1,
        name: "Production",
        description: "",
        kind: "dynamic",
        environments: [],
        tags: ["prod"],
        matchAll: false,
        members: ["local"],
        createdBy: "admin",
        createdAt: "2027-03-01T10:00:00Z",
        updatedAt: "2027-03-01T10:00:00Z",
      },
    ];
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: list }),
      "PUT /api/v1/environments/edge/tags": (c) => {
        const body = c.body as { tags: string[] };
        list = [local, { ...edge, tags: body.tags }];
        return json(200, body);
      },
      "GET /api/v1/environment-groups": () => json(200, { groups }),
      "POST /api/v1/environment-groups": (c) =>
        json(201, { ...groups[0], ...(c.body as object), id: 2, members: ["edge"] }),
      "DELETE /api/v1/environment-groups/1": () => new Response(null, { status: 204 }),
    });
    renderApp("/environments");

    const table = await screen.findByRole("table");
    const localRow = within(table).getByText("Local host").closest("tr")!;
    expect(within(localRow).getByText("prod")).toBeInTheDocument();
    const edgeRow = within(table).getByText("Edge host").closest("tr")!;
    fireEvent.click(within(edgeRow).getByRole("button", { name: "Tags of Edge host" }));
    const tagsDialog = await screen.findByRole("dialog", { name: "Tags of Edge host" });
    const input = within(tagsDialog).getByLabelText<HTMLInputElement>(/^Tags/);
    // Mantine takes typing only into the focused input.
    act(() => input.focus());
    fireEvent.change(input, { target: { value: "dmz" } });
    fireEvent.keyDown(input, { key: "Enter" });
    fireEvent.click(within(tagsDialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ tags: ["dmz"] }),
    );
    expect(await within(edgeRow).findByText("dmz")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Groups" }));
    const groupTable = await screen.findByRole("table");
    const prodRow = within(groupTable).getByText("Production").closest("tr")!;
    expect(within(prodRow).getByText("any of")).toBeInTheDocument();
    expect(within(prodRow).getByText("Local host")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add group" }));
    const dialog = await screen.findByRole("dialog", { name: "Add group" });
    fireEvent.change(within(dialog).getByLabelText(/^Name/), { target: { value: "Edge" } });
    fireEvent.click(within(dialog).getByText("Chosen environments"));
    const envs = within(dialog).getByLabelText("Environments");
    fireEvent.click(envs);
    fireEvent.click(await screen.findByRole("option", { name: "Edge host", hidden: true }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toEqual({
        name: "Edge",
        description: "",
        kind: "static",
        environments: ["edge"],
        tags: [],
        matchAll: false,
      }),
    );

    fireEvent.click(within(prodRow).getByRole("button", { name: "Remove group Production" }));
    const confirm = await screen.findByRole("dialog", { name: "Remove group Production?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(calls.some((c) => c.method === "DELETE")).toBe(true));
  });
  it("deploys a stack to a group (#104)", async () => {
    const group = {
      id: 1,
      name: "Production",
      description: "",
      kind: "dynamic",
      environments: [],
      tags: ["prod"],
      matchAll: false,
      members: ["local", "edge"],
      createdBy: "admin",
      createdAt: "2027-03-01T10:00:00Z",
      updatedAt: "2027-03-01T10:00:00Z",
    };
    const job = {
      id: "j1",
      kind: "group.deploy",
      title: "Deploy stack web to group Production",
      environment: "",
      status: "running",
      startedAt: "2027-03-01T10:00:00Z",
    };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [local, edge] }),
      "GET /api/v1/environment-groups": () => json(200, { groups: [group] }),
      "POST /api/v1/environment-groups/1/deploy": () =>
        json(202, { job, environments: ["local", "edge"] }),
      "GET /api/v1/jobs": () => json(200, { jobs: [job] }),
    });
    renderApp("/environments");
    fireEvent.click(await screen.findByRole("tab", { name: "Groups" }));
    fireEvent.click(await screen.findByRole("button", { name: "Deploy a stack to Production" }));
    const dialog = await screen.findByRole("dialog", { name: "Deploy a stack to Production" });
    expect(within(dialog).getByText(/To Local host, Edge host\./)).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText(/^Stack/), { target: { value: "web" } });
    fireEvent.change(within(dialog).getByLabelText(/^Compose file/), {
      target: { value: "services:\n  web:\n    image: nginx\n" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Deploy" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toEqual({
        stack: "web",
        namespace: "",
        compose: "services:\n  web:\n    image: nginx\n",
        env: "",
        prePull: true,
        parallel: 1,
        retries: 1,
        removeOrphans: false,
      }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: /Deploy a stack/ })).not.toBeInTheDocument(),
    );
  });
  it("runs a script on a group now and schedules it on each host (#105)", async () => {
    const group = {
      id: 1,
      name: "Production",
      description: "",
      kind: "static",
      environments: ["local", "edge"],
      tags: [],
      matchAll: false,
      members: ["local", "edge"],
      createdBy: "admin",
      createdAt: "2027-03-01T10:00:00Z",
      updatedAt: "2027-03-01T10:00:00Z",
    };
    const job = {
      id: "j2",
      kind: "group.script",
      title: "Run a script on group Production",
      environment: "",
      status: "running",
      startedAt: "2027-03-01T10:00:00Z",
    };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [local, edge] }),
      "GET /api/v1/environment-groups": () => json(200, { groups: [group] }),
      "POST /api/v1/environment-groups/1/script": () =>
        json(202, { job, environments: ["local", "edge"] }),
      "POST /api/v1/environment-groups/1/schedules": () =>
        json(200, {
          results: [
            { environment: "local", schedule: { id: 1 } },
            { environment: "edge", error: "scripts on the host are off" },
          ],
        }),
      "GET /api/v1/jobs": () => json(200, { jobs: [job] }),
    });
    renderApp("/environments");
    fireEvent.click(await screen.findByRole("tab", { name: "Groups" }));

    fireEvent.click(await screen.findByRole("button", { name: "Run a script on Production" }));
    let dialog = await screen.findByRole("dialog", { name: "Run a script on Production" });
    fireEvent.change(within(dialog).getByLabelText(/^Script/), { target: { value: "df -h" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Run" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path.endsWith("/script"))?.body).toEqual({
        script: "df -h",
        timeout: 0,
        parallel: 10,
      }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: /Run a script/ })).not.toBeInTheDocument(),
    );

    fireEvent.click(screen.getByRole("button", { name: "Run a script on Production" }));
    dialog = await screen.findByRole("dialog", { name: "Run a script on Production" });
    fireEvent.click(within(dialog).getByText("On a schedule on each host"));
    fireEvent.change(within(dialog).getByLabelText(/^Script/), {
      target: { value: "apt-get clean" },
    });
    fireEvent.change(within(dialog).getByLabelText(/^Schedule name/), {
      target: { value: "Nightly clean" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create schedules" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path.endsWith("/schedules"))?.body).toMatchObject({
        name: "Nightly clean",
        kind: "host.script",
        target: "apt-get clean",
        cron: "0 3 * * *",
      }),
    );
    expect(await within(dialog).findByText("scripts on the host are off")).toBeInTheDocument();
    expect(within(dialog).getByText(/Local host:/)).toHaveTextContent("Local host: created");
  });
  it("keeps configs and delivers them to a group (#106)", async () => {
    const nginx = {
      id: 7,
      name: "nginx",
      description: "",
      files: [{ path: "site.conf", size: 9, mode: 420 }],
      createdBy: "admin",
      createdAt: "2027-03-01T10:00:00Z",
      updatedAt: "2027-03-01T10:00:00Z",
    };
    const group = {
      id: 1,
      name: "Production",
      description: "",
      kind: "static",
      environments: ["local"],
      tags: [],
      matchAll: false,
      members: ["local"],
      createdBy: "admin",
      createdAt: "2027-03-01T10:00:00Z",
      updatedAt: "2027-03-01T10:00:00Z",
    };
    const job = {
      id: "j3",
      kind: "config.deliver",
      title: "Deliver config nginx to group Production",
      environment: "",
      status: "running",
      startedAt: "2027-03-01T10:00:00Z",
    };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [local, edge] }),
      "GET /api/v1/configs": () => json(200, { configs: [nginx] }),
      "GET /api/v1/configs/7": () =>
        json(200, {
          ...nginx,
          content: [{ path: "site.conf", content: btoa("server {}"), mode: 420 }],
        }),
      "PUT /api/v1/configs/7": (c) => json(200, { ...nginx, ...(c.body as object) }),
      "POST /api/v1/configs": (c) => json(201, { ...nginx, ...(c.body as object), id: 8 }),
      "GET /api/v1/environment-groups": () => json(200, { groups: [group] }),
      "POST /api/v1/configs/7/deliver": () => json(202, { job, environments: ["local"] }),
      "GET /api/v1/jobs": () => json(200, { jobs: [job] }),
    });
    renderApp("/environments");
    fireEvent.click(await screen.findByRole("tab", { name: "Configs" }));
    const table = await screen.findByRole("table", { name: "Configs" });
    expect(within(table).getByText("site.conf (9 B)")).toBeInTheDocument();

    // Editing loads the content as text and saves it back as base64.
    fireEvent.click(within(table).getByRole("button", { name: "Edit config nginx" }));
    let dialog = await screen.findByRole("dialog", { name: "Edit config nginx" });
    const content = await within(dialog).findByLabelText("Content of site.conf");
    expect(content).toHaveValue("server {}");
    fireEvent.change(content, { target: { value: "server { listen 80; }" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
        name: "nginx",
        description: "",
        files: [{ path: "site.conf", content: btoa("server { listen 80; }"), mode: 0o644 }],
      }),
    );

    fireEvent.click(within(table).getByRole("button", { name: "Deliver nginx" }));
    dialog = await screen.findByRole("dialog", { name: "Deliver nginx" });
    fireEvent.click(within(dialog).getByLabelText(/^Group/, { selector: "input" }));
    fireEvent.click(await screen.findByRole("option", { name: "Production (1)", hidden: true }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Deliver" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path.endsWith("/deliver"))?.body).toEqual({
        group: 1,
        parallel: 5,
      }),
    );
  });
  it("rotates the key of an online agent (#101)", async () => {
    const online = {
      ...edge,
      agent: {
        ...edge.agent,
        online: true,
        compatible: true,
        keyRotatedAt: "2027-01-01T00:00:00Z",
      },
    };
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments": () => json(200, { environments: [local, online] }),
      "POST /api/v1/environments/edge/agent-key": () =>
        json(200, { ...online, agent: { ...online.agent, keyRotatedAt: "2027-03-01T10:00:00Z" } }),
    });
    renderApp("/environments");
    const table = await screen.findByRole("table");
    const row = within(table).getByText("Edge host").closest("tr")!;
    fireEvent.click(within(row).getByRole("button", { name: "Rotate the key of Edge host" }));
    await waitFor(() =>
      expect(calls.some((c) => c.method === "POST" && c.path.endsWith("/agent-key"))).toBe(true),
    );
    expect(await screen.findByText("The key of Edge host's agent was rotated")).toBeInTheDocument();
  });
});

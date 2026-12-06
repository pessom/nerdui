// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderApp, signedIn } from "../../test/render";
import { fakeApi, json } from "../../test/server";
import { imageReference, registryHost } from "./browse";

const base = "/api/v1/environments/local/registries/browse";

describe("registry helpers", () => {
  it("names registries and references", () => {
    expect(registryHost("https://index.docker.io/v1/")).toBe("docker.io");
    expect(registryHost("https://reg.local:5000")).toBe("reg.local:5000");
    expect(imageReference("docker.io", "library/nginx", "1.27")).toBe("nginx:1.27");
    expect(imageReference("reg.local:5000", "team/app", "v1")).toBe("reg.local:5000/team/app:v1");
  });
});

/** Browsing registries (#50, #94, ADR-0066). */
describe("registry browser", () => {
  it("searches a registry, opens a repository, copies and deletes a tag", async () => {
    const { calls } = fakeApi({
      ...signedIn,
      "GET /api/v1/environments/local/registries": () =>
        json(200, { registries: [{ server: "reg.local:5000", username: "ci" }] }),
      [`GET ${base}/search`]: () => json(200, { repositories: [{ name: "team/app" }] }),
      [`GET ${base}/tags`]: () => json(200, { tags: [{ name: "v1" }, { name: "v2" }] }),
      [`GET ${base}/tag`]: () =>
        json(200, {
          name: "v1",
          digest: "sha256:abc",
          mediaType: "application/vnd.oci.image.index.v1+json",
          platforms: [{ os: "linux", architecture: "arm64", digest: "sha256:d", size: 2048 }],
        }),
      [`POST ${base}/retag`]: () => new Response(null, { status: 204 }),
      [`DELETE ${base}/tag`]: () => json(200, { digest: "sha256:abc" }),
    });
    renderApp("/env/local/registries");
    const section = await screen.findByRole("region", { name: "Browse registry" });
    fireEvent.change(within(section).getByLabelText("Registry"), {
      target: { value: "reg.local:5000" },
    });
    fireEvent.change(within(section).getByLabelText("Repository or filter"), {
      target: { value: "app" },
    });
    fireEvent.click(within(section).getByRole("button", { name: "Search" }));
    fireEvent.click(await within(section).findByRole("button", { name: "team/app" }));
    expect(calls.find((c) => c.path === `${base}/search`)?.query.get("registry")).toBe(
      "reg.local:5000",
    );

    const tags = await within(section).findByRole("table", { name: "Tags" });
    expect(within(tags).getByText("v2")).toBeInTheDocument();
    fireEvent.click(within(tags).getByRole("button", { name: "Details of v1" }));
    expect(await screen.findByText("linux/arm64")).toBeInTheDocument();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });

    fireEvent.click(within(tags).getByRole("button", { name: "Copy v1" }));
    const copy = await screen.findByRole("dialog", { name: "Copy team/app:v1" });
    fireEvent.change(within(copy).getByLabelText(/New tag/), { target: { value: "stable" } });
    fireEvent.click(within(copy).getByRole("button", { name: "Copy" }));
    await waitFor(() =>
      expect(calls.find((c) => c.path === `${base}/retag`)?.body).toEqual({
        registry: "reg.local:5000",
        repository: "team/app",
        tag: "v1",
        newTag: "stable",
      }),
    );

    fireEvent.click(within(tags).getByRole("button", { name: "Delete v2" }));
    const del = await screen.findByRole("dialog", { name: "Delete team/app:v2?" });
    expect(within(del).getByText(/other tags of the same image go with it/)).toBeInTheDocument();
    fireEvent.click(within(del).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "DELETE")?.query.get("tag")).toBe("v2"),
    );
  });

  it("offers no delete on Docker Hub", async () => {
    fakeApi({
      ...signedIn,
      "GET /api/v1/environments/local/registries": () => json(200, { registries: [] }),
      [`GET ${base}/search`]: () =>
        json(200, { repositories: [{ name: "nginx", official: true, stars: 3 }] }),
      [`GET ${base}/tags`]: () =>
        json(200, { tags: [{ name: "1.27", size: 4096, updated: "2027-01-01T00:00:00Z" }] }),
    });
    renderApp("/env/local/registries");
    const section = await screen.findByRole("region", { name: "Browse registry" });
    fireEvent.change(within(section).getByLabelText("Search Docker Hub"), {
      target: { value: "nginx" },
    });
    fireEvent.click(within(section).getByRole("button", { name: "Search" }));
    fireEvent.click(await within(section).findByRole("button", { name: "nginx" }));
    const tags = await within(section).findByRole("table", { name: "Tags" });
    expect(within(tags).getByText("4.0 KiB")).toBeInTheDocument();
    expect(within(tags).getByRole("button", { name: "Copy 1.27" })).toBeInTheDocument();
    expect(within(tags).queryByRole("button", { name: "Delete 1.27" })).not.toBeInTheDocument();
  });
});

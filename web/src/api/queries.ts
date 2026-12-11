// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { queryOptions } from "@tanstack/react-query";
import { api, setCsrfToken, unwrap, type components } from "./client";

export type SessionResponse = components["schemas"]["SessionResponse"];
export type EnvironmentStatus = components["schemas"]["EnvironmentStatus"];
export type Environment = components["schemas"]["Environment"];
export type Enrolment = components["schemas"]["Enrolment"];
export type EnvironmentGroup = components["schemas"]["EnvironmentGroup"];
export type Config = components["schemas"]["Config"];
export type ConfigFile = components["schemas"]["ConfigFile"];
export type VersionResponse = components["schemas"]["VersionResponse"];

/** Query keys. Everything of an environment lives under ["env", id] (invalidated by events). */
export const keys = {
  me: ["me"] as const,
  jobs: ["jobs"] as const,
  users: ["users"] as const,
  roles: ["roles"] as const,
  setup: ["setup"] as const,
  version: ["version"] as const,
  environments: ["environments"] as const,
  environmentGroups: ["environment-groups"] as const,
  configs: ["configs"] as const,
  env: (env: string) => ["env", env] as const,
  envStatus: (env: string) => ["env", env, "status"] as const,
  envInfo: (env: string) => ["env", env, "info"] as const,
  namespaces: (env: string) => ["env", env, "namespaces"] as const,
  containers: (env: string, ns: string) => ["env", env, "containers", ns] as const,
  /** Under containers(env, ns), so container actions refresh it too. */
  images: (env: string, ns: string) => ["env", env, "images", ns] as const,
  /** Image lists of every namespace, including the one of all namespaces (#276). */
  imageLists: (env: string) => ["env", env, "images"] as const,
  registries: (env: string) => ["env", env, "registries"] as const,
  volumes: (env: string, ns: string) => ["env", env, "volumes", ns] as const,
  /** Volumes lists of every namespace, including the one of all namespaces (#276). */
  volumeLists: (env: string) => ["env", env, "volumes"] as const,
  networks: (env: string, ns: string) => ["env", env, "networks", ns] as const,
  /** Networks lists of every namespace, including the one of all namespaces (#276). */
  networkLists: (env: string) => ["env", env, "networks"] as const,
  ports: (env: string) => ["env", env, "ports"] as const,
  /** Under containers(env, ns): container events and actions refresh stacks too. */
  stacks: (env: string, ns: string) => ["env", env, "containers", ns, "stacks"] as const,
  prometheus: (env: string) => ["env", env, "settings", "prometheus"] as const,
  statsHistory: (env: string, ns: string, id: string, range: string) =>
    ["env", env, "containers", ns, "stats-history", id, range] as const,
  containerInspect: (env: string, ns: string, id: string, size: boolean) =>
    ["env", env, "containers", ns, "inspect", id, size] as const,
};

export const meQuery = queryOptions({
  queryKey: keys.me,
  queryFn: async (): Promise<SessionResponse> => {
    const s = await unwrap(api.GET("/api/v1/auth/me"));
    setCsrfToken(s.csrfToken);
    return s;
  },
  retry: false,
  staleTime: 60_000,
});

export const setupQuery = queryOptions({
  queryKey: keys.setup,
  queryFn: () => unwrap(api.GET("/api/v1/setup")),
  retry: false,
});

export const versionQuery = queryOptions({
  queryKey: keys.version,
  queryFn: () => unwrap(api.GET("/api/v1/version")),
  staleTime: 5 * 60_000,
});

export const environmentsQuery = queryOptions({
  queryKey: keys.environments,
  queryFn: async () => (await unwrap(api.GET("/api/v1/environments"))).environments,
  staleTime: 5 * 60_000,
});

/** Configs the server delivers to hosts (#106, ADR-0072). */
export const configsQuery = queryOptions({
  queryKey: keys.configs,
  queryFn: async () => (await unwrap(api.GET("/api/v1/configs"))).configs,
});

/** Groups of environments with their members (#103, ADR-0069). */
export const environmentGroupsQuery = queryOptions({
  queryKey: keys.environmentGroups,
  queryFn: async () => (await unwrap(api.GET("/api/v1/environment-groups"))).groups,
});

export const envStatusQuery = (env: string) =>
  queryOptions({
    queryKey: keys.envStatus(env),
    queryFn: () => unwrap(api.GET("/api/v1/environments/{env}", { params: { path: { env } } })),
  });

export type SystemInfo = components["schemas"]["SystemInfo"];

/** Host and runtime information (#66); changes rarely, so it is not refetched on focus. */
export const envInfoQuery = (env: string) =>
  queryOptions({
    queryKey: keys.envInfo(env),
    queryFn: () =>
      unwrap(api.GET("/api/v1/environments/{env}/info", { params: { path: { env } } })),
    staleTime: 60_000,
    retry: false,
  });

export type UserDetail = components["schemas"]["UserDetail"];

export const usersQuery = queryOptions({
  queryKey: keys.users,
  queryFn: async () => (await unwrap(api.GET("/api/v1/users"))).users,
});

export type Role = components["schemas"]["Role"];

export const rolesQuery = queryOptions({
  queryKey: keys.roles,
  queryFn: () => unwrap(api.GET("/api/v1/roles")),
});

export const namespacesQuery = (env: string) =>
  queryOptions({
    queryKey: keys.namespaces(env),
    queryFn: () =>
      unwrap(api.GET("/api/v1/environments/{env}/namespaces", { params: { path: { env } } })),
    retry: false,
  });

export type Image = components["schemas"]["Image"];
export type Job = components["schemas"]["Job"];
export type Registry = components["schemas"]["Registry"];

export const registriesQuery = (env: string) =>
  queryOptions({
    queryKey: keys.registries(env),
    queryFn: async () =>
      (
        await unwrap(
          api.GET("/api/v1/environments/{env}/registries", { params: { path: { env } } }),
        )
      ).registries,
  });
export type HistoryEvent = components["schemas"]["HistoryEvent"];
export type JobFrame = components["schemas"]["JobFrame"];

/** Background jobs (#126); polled while any job runs. */
export const jobsQuery = queryOptions({
  queryKey: keys.jobs,
  queryFn: async () => (await unwrap(api.GET("/api/v1/jobs"))).jobs,
  refetchInterval: (q) => (q.state.data?.some((j) => j.status === "running") ? 2000 : false),
});

/** Images of a namespace (#42); refetched on environment events like containers. */
export const imagesQuery = (env: string, namespace: string) =>
  queryOptions({
    queryKey: keys.images(env, namespace),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/images", {
          params: { path: { env }, query: { namespace } },
        }),
      ),
  });

export const containersQuery = (env: string, namespace: string) =>
  queryOptions({
    queryKey: keys.containers(env, namespace),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/containers", {
          params: { path: { env }, query: { namespace } },
        }),
      ),
  });

export type ContainerInspect = components["schemas"]["ContainerInspect"];

export const containerInspectQuery = (env: string, namespace: string, id: string, size = false) =>
  queryOptions({
    queryKey: keys.containerInspect(env, namespace, id, size),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/containers/{id}/inspect", {
          params: { path: { env, id }, query: { namespace, size } },
        }),
      ),
    // The size walks the container's filesystem: never polled (#90).
    ...(size && { refetchInterval: false as const }),
  });

export type PrometheusSettings = components["schemas"]["PrometheusSettings"];
export type PrometheusSettingsInput = components["schemas"]["PrometheusSettingsInput"];

/** The environment's Prometheus connection for the metrics history (#176). */
export const prometheusSettingsQuery = (env: string) =>
  queryOptions({
    queryKey: keys.prometheus(env),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/settings/prometheus", { params: { path: { env } } }),
      ),
  });

export type StatsHistory = components["schemas"]["StatsHistory"];

/** Metrics history of a container from Prometheus (#176), refreshed every minute. */
export const statsHistoryQuery = (
  env: string,
  ns: string,
  id: string,
  range: "1h" | "6h" | "24h" | "7d",
) =>
  queryOptions({
    queryKey: keys.statsHistory(env, ns, id, range),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/containers/{id}/stats/history", {
          params: { path: { env, id }, query: { namespace: ns, range } },
        }),
      ),
    refetchInterval: 60_000,
    retry: false,
  });

export type Volume = components["schemas"]["Volume"];

/** Volumes of a namespace (#57); size walks every volume, so it is a separate, on-demand query. */
export const volumesQuery = (env: string, namespace: string, size = false) =>
  queryOptions({
    queryKey: [...keys.volumes(env, namespace), { size }] as const,
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/volumes", {
          params: { path: { env }, query: { namespace, size } },
        }),
      ),
    staleTime: size ? Infinity : 0,
    // Sizes walk every volume: never polled (#90).
    ...(size && { refetchInterval: false as const }),
  });

export type Network = components["schemas"]["Network"];
export type NetworkSpec = components["schemas"]["NetworkSpec"];

/** CNI networks of a namespace with their containers (#60). */
export const networksQuery = (env: string, namespace: string) =>
  queryOptions({
    queryKey: keys.networks(env, namespace),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/networks", {
          params: { path: { env }, query: { namespace } },
        }),
      ),
  });

export type PortEntry = components["schemas"]["PortEntry"];

/** Published and exposed ports of all containers of the host, with conflicts (#62). */
export const portsQuery = (env: string) =>
  queryOptions({
    queryKey: keys.ports(env),
    queryFn: () =>
      unwrap(api.GET("/api/v1/environments/{env}/ports", { params: { path: { env } } })),
  });

export type Stack = components["schemas"]["Stack"];

/** Compose stacks of a namespace with their status (#24). */
export const stacksQuery = (env: string, namespace: string) =>
  queryOptions({
    queryKey: keys.stacks(env, namespace),
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/stacks", {
          params: { path: { env }, query: { namespace } },
        }),
      ),
  });

/** One stack with its services and containers (#24). */
export const stackQuery = (env: string, namespace: string, name: string) =>
  queryOptions({
    queryKey: [...keys.stacks(env, namespace), name] as const,
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/stacks/{name}", {
          params: { path: { env, name }, query: { namespace } },
        }),
      ),
  });

export type GitCredential = components["schemas"]["GitCredential"];
export type GitKnownHost = components["schemas"]["GitKnownHost"];

/**
 * Saved Git credentials of an environment's Git stacks and builds (#93); secrets are never
 * returned. A remote host's are kept by its agent, which clones (ADR-0062).
 */
export const gitCredentialsQuery = (env: string) =>
  queryOptions({
    queryKey: ["git", "credentials", env] as const,
    queryFn: () =>
      unwrap(api.GET("/api/v1/git/credentials", { params: { query: { environment: env } } })),
  });

/** SSH host keys trusted on first use by an environment (ADR-0039). */
export const gitKnownHostsQuery = (env: string) =>
  queryOptions({
    queryKey: ["git", "known-hosts", env] as const,
    queryFn: () =>
      unwrap(api.GET("/api/v1/git/known-hosts", { params: { query: { environment: env } } })),
  });

/** Compose projects in --stacks-scan-dirs that can be adopted (#25). */
export const stackCandidatesQuery = (env: string) =>
  queryOptions({
    queryKey: ["env", env, "stack-candidates"] as const,
    queryFn: () =>
      unwrap(api.GET("/api/v1/environments/{env}/stack-candidates", { params: { path: { env } } })),
  });

export type Summary = components["schemas"]["Summary"];

/** Counts of all namespaces and disk usage (#63); volume sizes only on request. */
export const summaryQuery = (env: string, volumeSizes = false) =>
  queryOptions({
    // Under env: container events refresh the counters.
    queryKey: [...keys.env(env), "summary", { volumeSizes }] as const,
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/summary", {
          params: { path: { env }, query: { volumeSizes } },
        }),
      ),
    // Volume sizes walk every volume: never polled (#90).
    ...(volumeSizes && { refetchInterval: false as const }),
  });

export type ImageUpdateOverview = components["schemas"]["ImageUpdateOverview"];
export type ImageUpdateStatus = components["schemas"]["ImageUpdateStatus"];

/** Update checks of a namespace's images (#53); under env, so pulls refresh the comparison. */
export const imageUpdatesQuery = (env: string, namespace: string) =>
  queryOptions({
    queryKey: ["env", env, "image-updates", namespace] as const,
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/image-updates", {
          params: { path: { env }, query: { namespace } },
        }),
      ),
    retry: false,
  });

export type AutoUpdateEntry = components["schemas"]["AutoUpdateEntry"];

/** The log of automatic updates of a namespace (#54). */
export const autoUpdatesQuery = (env: string, namespace: string) =>
  queryOptions({
    queryKey: ["env", env, "auto-updates", namespace] as const,
    queryFn: () =>
      unwrap(
        api.GET("/api/v1/environments/{env}/auto-updates", {
          params: { path: { env }, query: { namespace } },
        }),
      ),
    retry: false,
  });

/** Image update status by reference; empty while loading or when checks are unavailable. */
export function updatesByRef(o?: ImageUpdateOverview): Map<string, ImageUpdateStatus> {
  return new Map((o?.images ?? []).map((s) => [s.ref, s]));
}

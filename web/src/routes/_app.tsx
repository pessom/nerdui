// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { AppShell, Burger, Group, ScrollArea, Text } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useQuery } from "@tanstack/react-query";
import {
  IconActivity,
  IconApi,
  IconDatabase,
  IconFolders,
  IconNetwork,
  IconPlug,
  IconSettings,
  IconTerminal2,
  IconStack2,
  IconTemplate,
  IconBox,
  IconKey,
  IconLayoutDashboard,
  IconStack3,
  IconClock,
  IconListDetails,
  IconListSearch,
  IconUsers,
  IconServer2,
} from "@tabler/icons-react";
import { Link, Outlet, createFileRoute, redirect, useParams } from "@tanstack/react-router";
import { ApiError } from "../api/client";
import { environmentsQuery, meQuery, setupQuery } from "../api/queries";
import { Footer } from "../components/Footer";
import { RouterNavLink } from "../components/RouterNavLink";
import { ThemeToggle } from "../components/ThemeToggle";
import { UserMenu } from "../components/UserMenu";
import { useJobsPanel } from "../features/jobs/JobsContext";
import { JobsIndicator, JobsProvider } from "../features/jobs/JobsPanel";
import { PreferencesProvider } from "../features/preferences/PreferencesProvider";
import { allows, type Permission } from "../lib/permissions";
import { defaultEnvironment } from "../features/environments/agent";

/**
 * Pathless layout for everything behind authentication: resolves the session (ADR-0005)
 * and renders the application shell.
 */
export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ context, location }) => {
    let session;
    try {
      session = await context.queryClient.ensureQueryData(meQuery);
    } catch (err) {
      if (!(err instanceof ApiError) || err.status !== 401) throw err;
      const setup = await context.queryClient.fetchQuery(setupQuery).catch(() => null);
      if (setup?.required) throw redirect({ to: "/setup" });
      throw redirect({ to: "/login", search: { redirect: location.href } });
    }
    // A temporary password must be replaced before anything else (#74).
    if (session.user.mustChangePassword) {
      throw redirect({ to: "/change-password", search: { redirect: location.href } });
    }
    // Two-factor authentication required by the administrator (#75).
    if (session.mfaSetupRequired) {
      throw redirect({ to: "/setup-mfa", search: { redirect: location.href } });
    }
    return { session };
  },
  component: AppLayout,
});

function AppLayout() {
  const [opened, { toggle, close }] = useDisclosure();
  const { session } = Route.useRouteContext();
  const params = useParams({ strict: false }) as { env?: string };
  const can = (a: Permission) => allows(session, a);
  // Outside an environment's pages, its items lead to the default environment; a server
  // without a local environment and without agents has none (ADR-0062).
  const envs = useQuery({ ...environmentsQuery, enabled: !params.env && can("system:read") });
  const env = params.env ?? defaultEnvironment(envs.data) ?? "local";
  const hasEnv = !!params.env || !envs.data || envs.data.length > 0;

  return (
    <PreferencesProvider>
      <JobsProvider>
        <AppShell
          header={{ height: 56 }}
          navbar={{ width: 220, breakpoint: "sm", collapsed: { mobile: !opened } }}
          footer={{ height: 32 }}
          padding="md"
        >
          <AppShell.Header>
            <Group h="100%" px="md" justify="space-between" wrap="nowrap">
              <Group gap="sm" wrap="nowrap">
                <Burger
                  opened={opened}
                  onClick={toggle}
                  hiddenFrom="sm"
                  size="sm"
                  aria-label="Toggle navigation"
                />
                <Text
                  fw={700}
                  size="lg"
                  component={Link}
                  to="/"
                  style={{ textDecoration: "none" }}
                  c="inherit"
                >
                  nerdui
                </Text>
              </Group>
              <Group gap="xs" wrap="nowrap">
                <HeaderJobs />
                <ThemeToggle />
                <UserMenu username={session.user.username} />
              </Group>
            </Group>
          </AppShell.Header>

          <AppShell.Navbar p="xs" component="nav" aria-label="Main navigation">
            <ScrollArea>
              {/* Only implemented sections are listed; new features add their items here. */}
              {hasEnv && (
                <>
                  {can("system:read") && (
                    <RouterNavLink
                      to="/env/$env"
                      params={{ env }}
                      // The remembered namespace may be in the URL (?ns=); Overview ignores it.
                      activeOptions={{ exact: true, includeSearch: false }}
                      label="Overview"
                      leftSection={<IconLayoutDashboard size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("containers:read") && (
                    <RouterNavLink
                      to="/env/$env/containers"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Containers"
                      leftSection={<IconBox size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("stacks:read") && (
                    <RouterNavLink
                      to="/env/$env/stacks"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Stacks"
                      leftSection={<IconStack2 size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("stacks:read") && (
                    <RouterNavLink
                      to="/env/$env/templates"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Templates"
                      leftSection={<IconTemplate size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("images:read") && (
                    <RouterNavLink
                      to="/env/$env/images"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Images"
                      leftSection={<IconStack3 size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("volumes:read") && (
                    <RouterNavLink
                      to="/env/$env/volumes"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Volumes"
                      leftSection={<IconDatabase size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("networks:read") && (
                    <RouterNavLink
                      to="/env/$env/networks"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Networks"
                      leftSection={<IconNetwork size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("containers:read") && (
                    <RouterNavLink
                      to="/env/$env/ports"
                      params={{ env }}
                      label="Ports"
                      leftSection={<IconPlug size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("registries:read") && (
                    <RouterNavLink
                      to="/env/$env/registries"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Registries"
                      leftSection={<IconKey size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("system:read") && (
                    <RouterNavLink
                      to="/env/$env/events"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Events"
                      leftSection={<IconActivity size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("namespaces:read") && (
                    <RouterNavLink
                      to="/env/$env/namespaces"
                      params={{ env }}
                      search={(prev: { ns?: string }) => ({ ns: prev.ns })}
                      label="Namespaces"
                      leftSection={<IconFolders size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("host:exec") && (
                    <RouterNavLink
                      to="/env/$env/host-shell"
                      params={{ env }}
                      label="Host shell"
                      leftSection={<IconTerminal2 size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                  {can("settings:read") && (
                    <RouterNavLink
                      to="/env/$env/settings"
                      params={{ env }}
                      label="Settings"
                      leftSection={<IconSettings size={18} stroke={1.5} />}
                      onClick={close}
                    />
                  )}
                </>
              )}
              {can("settings:read") && (
                <RouterNavLink
                  to="/settings"
                  label="Server settings"
                  leftSection={<IconSettings size={18} stroke={1.5} />}
                  onClick={close}
                />
              )}
              {can("users:read") && (
                <RouterNavLink
                  to="/users"
                  label="Users"
                  leftSection={<IconUsers size={18} stroke={1.5} />}
                  onClick={close}
                />
              )}
              {can("environments:write") && (
                <RouterNavLink
                  to="/environments"
                  label="Environments"
                  leftSection={<IconServer2 size={18} stroke={1.5} />}
                  onClick={close}
                />
              )}
              {can("procedures:read") && (
                <RouterNavLink
                  to="/procedures"
                  label="Procedures"
                  leftSection={<IconListDetails size={18} stroke={1.5} />}
                  onClick={close}
                />
              )}
              {can("settings:read") && (
                <RouterNavLink
                  to="/schedules"
                  label="Schedules"
                  leftSection={<IconClock size={18} stroke={1.5} />}
                  onClick={close}
                />
              )}
              {can("audit:read") && (
                <RouterNavLink
                  to="/audit"
                  label="Audit log"
                  leftSection={<IconListSearch size={18} stroke={1.5} />}
                  onClick={close}
                />
              )}
              <RouterNavLink
                to="/api-docs"
                label="API"
                leftSection={<IconApi size={18} stroke={1.5} />}
                onClick={close}
              />
            </ScrollArea>
          </AppShell.Navbar>

          <AppShell.Main>
            <Outlet />
          </AppShell.Main>

          <AppShell.Footer>
            <Group h="100%" justify="center">
              <Footer />
            </Group>
          </AppShell.Footer>
        </AppShell>
      </JobsProvider>
    </PreferencesProvider>
  );
}

function HeaderJobs() {
  const panel = useJobsPanel();
  return <JobsIndicator onOpen={() => panel.open()} />;
}

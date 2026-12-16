// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Stack, Text, Title } from "@mantine/core";
import { createFileRoute } from "@tanstack/react-router";
import { ReadOnlyUnless } from "../../components/ReadOnlyUnless";
import { BackupSettingsCard } from "../../features/settings/BackupSettingsCard";
import { DeployPolicySettingsCard } from "../../features/settings/DeployPolicySettingsCard";
import { GitOpsSettingsCard } from "../../features/settings/GitOpsSettingsCard";
import { NotificationsSettingsCard } from "../../features/settings/NotificationsSettingsCard";
import { OIDCSettingsCard } from "../../features/settings/OIDCSettingsCard";
import { SecretStoresSettingsCard } from "../../features/settings/SecretStoresSettingsCard";
import { SecuritySettingsCard } from "../../features/settings/SecuritySettingsCard";
import { allows } from "../../lib/permissions";

/**
 * Settings of the nerdui server itself, for all environments (ADR-0062): notifications (#86),
 * sign-in (#75, #76) and backups of nerdui's own data. Each host's settings are on its page.
 */
export const Route = createFileRoute("/_app/settings")({
  component: ServerSettingsPage,
});

function ServerSettingsPage() {
  const { session } = Route.useRouteContext();
  return (
    <Stack>
      <Title order={2}>Server settings</Title>
      <Text size="sm" c="dimmed">
        Settings of nerdui itself, for all environments. Settings of a host (variables, Git
        credentials, webhooks, backup targets, image updates) are on the Settings page of its
        environment.
      </Text>
      <ReadOnlyUnless action="settings:write">
        <NotificationsSettingsCard />
        <SecuritySettingsCard />
        <OIDCSettingsCard />
        <BackupSettingsCard />
        <DeployPolicySettingsCard />
        <SecretStoresSettingsCard />
      </ReadOnlyUnless>
      <GitOpsSettingsCard
        write={allows(session, "settings:write")}
        check={allows(session, "stacks:read")}
        apply={allows(session, "stacks:write") && allows(session, "stacks:deploy")}
      />
    </Stack>
  );
}

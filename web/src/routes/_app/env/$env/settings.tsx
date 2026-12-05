// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import { Alert, Stack, Text, Title } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute, getRouteApi } from "@tanstack/react-router";
import { envStatusQuery } from "../../../../api/queries";
import { WebhooksSettingsCard } from "../../../../features/settings/WebhooksSettingsCard";
import { GitCredentialsSettingsCard } from "../../../../features/settings/GitCredentialsSettingsCard";
import { NotificationsSettingsCard } from "../../../../features/settings/NotificationsSettingsCard";
import { ImageUpdatesSettingsCard } from "../../../../features/settings/ImageUpdatesSettingsCard";
import { SecuritySettingsCard } from "../../../../features/settings/SecuritySettingsCard";
import { OIDCSettingsCard } from "../../../../features/settings/OIDCSettingsCard";
import { BackupSettingsCard } from "../../../../features/settings/BackupSettingsCard";
import { VariablesSettingsCard } from "../../../../features/settings/VariablesSettingsCard";
import { BackupTargetsSettingsCard } from "../../../../features/settings/BackupTargetsSettingsCard";
import { PrometheusSettingsCard } from "../../../../features/settings/PrometheusSettingsCard";
import { HostAlertsSettingsCard } from "../../../../features/settings/HostAlertsSettingsCard";
import { ReadOnlyUnless } from "../../../../components/ReadOnlyUnless";
import { RouterAnchor } from "../../../../components/RouterAnchor";

const envRoute = getRouteApi("/_app/env/$env");

/** Settings of the environment (#176, #53) and notifications (#86), Git credentials (#93), incoming webhooks (#85). */
export const Route = createFileRoute("/_app/env/$env/settings")({
  component: SettingsPage,
});

function SettingsPage() {
  const { env } = Route.useParams();
  const { ns } = envRoute.useSearch();
  const status = useQuery(envStatusQuery(env));
  const namespace = ns ?? status.data?.defaultNamespace ?? "default";
  // A remote host's own settings are kept by its agent (ADR-0062); the server's settings
  // (notifications, sign-in, Git credentials, webhooks, backups of nerdui) stay on the server.
  const remote = status.data?.kind === "agent";
  return (
    <Stack>
      <Title order={2}>Settings</Title>
      {remote && (
        <Alert color="blue" title="Settings of this host">
          <Text size="sm">
            These settings are kept by the host&apos;s agent. Notifications, sign-in, Git
            credentials and backups of nerdui are server-wide: see the{" "}
            <RouterAnchor to="/env/$env/settings" params={{ env: "local" }} size="sm" inherit>
              settings of the server
            </RouterAnchor>
            . Webhooks of remote hosts come in a later release.
          </Text>
        </Alert>
      )}
      <ReadOnlyUnless action="settings:write">
        <PrometheusSettingsCard env={env} />
        <ImageUpdatesSettingsCard env={env} namespace={namespace} />
        {!remote && <NotificationsSettingsCard />}
        <HostAlertsSettingsCard env={env} />
        <VariablesSettingsCard env={env} />
        {!remote && <GitCredentialsSettingsCard />}
        {!remote && <WebhooksSettingsCard env={env} namespace={namespace} />}
        {!remote && <SecuritySettingsCard />}
        {!remote && <OIDCSettingsCard />}
        {!remote && <BackupSettingsCard />}
        <BackupTargetsSettingsCard env={env} />
      </ReadOnlyUnless>
    </Stack>
  );
}

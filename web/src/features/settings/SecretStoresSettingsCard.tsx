// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  ActionIcon,
  Alert,
  Button,
  Code,
  Group,
  Modal,
  MultiSelect,
  NumberInput,
  Paper,
  PasswordInput,
  SegmentedControl,
  Stack,
  Table,
  Text,
  TextInput,
  Textarea,
  Title,
  Tooltip,
} from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { IconPencil, IconPlugConnected, IconTrash } from "@tabler/icons-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import { environmentsQuery } from "../../api/queries";
import type { components } from "../../api/schema";

type Store = components["schemas"]["SecretStore"];
type Input = components["schemas"]["SecretStoreInput"];
type Settings = components["schemas"]["SecretStoreSettings"];

const storesKey = ["secret-stores"] as const;

interface Form {
  id?: number;
  name: string;
  kind: "vault" | "bitwarden";
  settings: Settings;
  environments: string[];
  /** Secret fields: empty keeps the stored ones when editing. */
  token: string;
  secretId: string;
  accessToken: string;
}

const blank: Form = {
  name: "",
  kind: "vault",
  settings: { kvVersion: 2, auth: "token" },
  environments: [],
  token: "",
  secretId: "",
  accessToken: "",
};

function toInput(f: Form): Input {
  const creds = { token: f.token, secretId: f.secretId, accessToken: f.accessToken };
  const changed = f.token !== "" || f.secretId !== "" || f.accessToken !== "";
  return {
    name: f.name.trim(),
    kind: f.kind,
    settings: f.settings,
    environments: f.environments,
    ...(changed || f.id === undefined ? { credentials: creds } : {}),
  };
}

/**
 * External secret stores (#36, ADR-0079): HashiCorp Vault / OpenBao and Bitwarden Secrets
 * Manager. Stack variables refer to them with secret://<store>/<path>#<key>.
 */
export function SecretStoresSettingsCard() {
  const queryClient = useQueryClient();
  const stores = useQuery({
    queryKey: storesKey,
    queryFn: async () => (await unwrap(api.GET("/api/v1/secret-stores"))).stores,
  });
  const envs = useQuery(environmentsQuery);
  const [form, setForm] = useState<Form>();
  const [checking, setChecking] = useState<{ store: Store; reference: string }>();
  const invalidate = () => void queryClient.invalidateQueries({ queryKey: storesKey });
  const save = useMutation({
    mutationFn: (f: Form) =>
      f.id === undefined
        ? unwrap(api.POST("/api/v1/secret-stores", { body: toInput(f) }))
        : unwrap(
            api.PUT("/api/v1/secret-stores/{id}", {
              params: { path: { id: f.id } },
              body: toInput(f),
            }),
          ),
    onSuccess: () => {
      setForm(undefined);
      invalidate();
      notifications.show({ color: "teal", message: "Secret store saved" });
    },
  });
  const remove = useMutation({
    mutationFn: (id: number) =>
      unwrapEmpty(api.DELETE("/api/v1/secret-stores/{id}", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
  const check = useMutation({
    mutationFn: ({ store, reference }: { store: Store; reference: string }) =>
      unwrap(
        api.POST("/api/v1/secret-stores/{id}/check", {
          params: { path: { id: store.id } },
          body: { reference },
        }),
      ),
  });
  const set = (patch: Partial<Settings>) =>
    form && setForm({ ...form, settings: { ...form.settings, ...patch } });
  const envOptions = (envs.data ?? []).map((e) => ({ value: e.id, label: e.name }));

  return (
    <Paper withBorder p="md" component="section" aria-label="Secret stores">
      <Stack>
        <Title order={4}>Secret stores</Title>
        <Text size="sm" c="dimmed">
          A stack variable whose value is{" "}
          <Code>secret://&lt;store&gt;/&lt;path&gt;#&lt;key&gt;</Code> gets the secret from the
          store when the stack is deployed: from Vault or OpenBao (KV path and key) or Bitwarden
          Secrets Manager (<Code>secret://&lt;store&gt;/&lt;secret ID&gt;</Code>). nerdui reads it
          on the server, for agents too; the value is not stored.
        </Text>
        {stores.isError && <Alert color="red">{stores.error.message}</Alert>}
        {stores.data && stores.data.length > 0 && (
          <Table verticalSpacing={4} aria-label="Stores">
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Name</Table.Th>
                <Table.Th>Kind</Table.Th>
                <Table.Th>Environments</Table.Th>
                <Table.Th />
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {stores.data.map((s) => (
                <Table.Tr key={s.id}>
                  <Table.Td>{s.name}</Table.Td>
                  <Table.Td>
                    {s.kind === "vault" ? `Vault ${s.settings.address ?? ""}` : "Bitwarden"}
                  </Table.Td>
                  <Table.Td>{s.environments.length ? s.environments.join(", ") : "all"}</Table.Td>
                  <Table.Td>
                    <Group gap={4} justify="flex-end" wrap="nowrap">
                      <Tooltip label="Check">
                        <ActionIcon
                          variant="subtle"
                          aria-label={`Check ${s.name}`}
                          onClick={() => {
                            check.reset();
                            setChecking({ store: s, reference: "" });
                          }}
                        >
                          <IconPlugConnected size={16} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Edit">
                        <ActionIcon
                          variant="subtle"
                          aria-label={`Edit ${s.name}`}
                          onClick={() =>
                            setForm({
                              ...blank,
                              id: s.id,
                              name: s.name,
                              kind: s.kind,
                              settings: s.settings,
                              environments: s.environments,
                            })
                          }
                        >
                          <IconPencil size={16} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Remove">
                        <ActionIcon
                          variant="subtle"
                          color="red"
                          aria-label={`Remove ${s.name}`}
                          loading={remove.isPending && remove.variables === s.id}
                          onClick={() => remove.mutate(s.id)}
                        >
                          <IconTrash size={16} />
                        </ActionIcon>
                      </Tooltip>
                    </Group>
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        )}
        {remove.isError && <Alert color="red">{remove.error.message}</Alert>}
        <Group>
          <Button
            variant="light"
            onClick={() => {
              save.reset();
              setForm(blank);
            }}
          >
            Add a secret store
          </Button>
        </Group>
      </Stack>

      <Modal
        opened={!!form}
        onClose={() => setForm(undefined)}
        title={form?.id === undefined ? "Add a secret store" : "Edit a secret store"}
      >
        {form && (
          <form
            onSubmit={(ev) => {
              ev.preventDefault();
              save.mutate(form);
            }}
          >
            <Stack gap="xs">
              {form.id === undefined && (
                <SegmentedControl
                  aria-label="Kind"
                  data={[
                    { value: "vault", label: "Vault / OpenBao" },
                    { value: "bitwarden", label: "Bitwarden" },
                  ]}
                  value={form.kind}
                  onChange={(v) =>
                    setForm({
                      ...form,
                      kind: v as Form["kind"],
                      settings: v === "vault" ? blank.settings : {},
                    })
                  }
                />
              )}
              <TextInput
                label="Name"
                description="Used in references: secret://<name>/…"
                required
                value={form.name}
                onChange={(e) => setForm({ ...form, name: e.currentTarget.value })}
              />
              {form.kind === "vault" ? (
                <>
                  <TextInput
                    label="Address"
                    placeholder="https://vault.example.com:8200"
                    required
                    value={form.settings.address ?? ""}
                    onChange={(e) => set({ address: e.currentTarget.value })}
                  />
                  <Group grow>
                    <TextInput
                      label="KV mount"
                      placeholder="secret"
                      value={form.settings.mount ?? ""}
                      onChange={(e) => set({ mount: e.currentTarget.value })}
                    />
                    <NumberInput
                      label="KV version"
                      min={1}
                      max={2}
                      value={form.settings.kvVersion ?? 2}
                      onChange={(v) => set({ kvVersion: Number(v) === 1 ? 1 : 2 })}
                    />
                    <TextInput
                      label="Namespace"
                      value={form.settings.namespace ?? ""}
                      onChange={(e) => set({ namespace: e.currentTarget.value })}
                    />
                  </Group>
                  <SegmentedControl
                    aria-label="Sign-in"
                    data={[
                      { value: "token", label: "Token" },
                      { value: "approle", label: "AppRole" },
                    ]}
                    value={form.settings.auth ?? "token"}
                    onChange={(v) => set({ auth: v as Settings["auth"] })}
                  />
                  {form.settings.auth === "approle" ? (
                    <>
                      <Group grow>
                        <TextInput
                          label="Role ID"
                          required
                          value={form.settings.roleId ?? ""}
                          onChange={(e) => set({ roleId: e.currentTarget.value })}
                        />
                        <TextInput
                          label="AppRole mount"
                          placeholder="approle"
                          value={form.settings.approleMount ?? ""}
                          onChange={(e) => set({ approleMount: e.currentTarget.value })}
                        />
                      </Group>
                      <PasswordInput
                        label="Secret ID"
                        placeholder={form.id === undefined ? "" : "(unchanged)"}
                        value={form.secretId}
                        onChange={(e) => setForm({ ...form, secretId: e.currentTarget.value })}
                      />
                    </>
                  ) : (
                    <PasswordInput
                      label="Token"
                      placeholder={form.id === undefined ? "" : "(unchanged)"}
                      value={form.token}
                      onChange={(e) => setForm({ ...form, token: e.currentTarget.value })}
                    />
                  )}
                </>
              ) : (
                <>
                  <PasswordInput
                    label="Access token"
                    description="Of a machine account that can read the secrets"
                    placeholder={form.id === undefined ? "0.…" : "(unchanged)"}
                    value={form.accessToken}
                    onChange={(e) => setForm({ ...form, accessToken: e.currentTarget.value })}
                  />
                  <Group grow>
                    <TextInput
                      label="Identity URL"
                      placeholder="https://identity.bitwarden.com"
                      value={form.settings.identityUrl ?? ""}
                      onChange={(e) => set({ identityUrl: e.currentTarget.value })}
                    />
                    <TextInput
                      label="API URL"
                      placeholder="https://api.bitwarden.com"
                      value={form.settings.apiUrl ?? ""}
                      onChange={(e) => set({ apiUrl: e.currentTarget.value })}
                    />
                  </Group>
                </>
              )}
              <Textarea
                label="Certificate authority (PEM)"
                description="Only if the store's certificate is not publicly trusted"
                autosize
                minRows={2}
                value={form.settings.caCert ?? ""}
                onChange={(e) => set({ caCert: e.currentTarget.value })}
              />
              <MultiSelect
                label="Environments"
                description="That may use the store; none: every environment"
                data={envOptions}
                value={form.environments}
                onChange={(v) => setForm({ ...form, environments: v })}
              />
              {save.isError && <Alert color="red">{save.error.message}</Alert>}
              <Group justify="flex-end">
                <Button type="submit" loading={save.isPending}>
                  Save
                </Button>
              </Group>
            </Stack>
          </form>
        )}
      </Modal>

      <Modal
        opened={!!checking}
        onClose={() => setChecking(undefined)}
        title={checking ? `Check ${checking.store.name}` : ""}
      >
        {checking && (
          <form
            onSubmit={(ev) => {
              ev.preventDefault();
              check.mutate(checking);
            }}
          >
            <Stack gap="xs">
              <TextInput
                label="Reference"
                description="Optional: also read this secret (its value is not shown)"
                placeholder={`secret://${checking.store.name}/…`}
                value={checking.reference}
                onChange={(e) => setChecking({ ...checking, reference: e.currentTarget.value })}
              />
              {check.data?.ok && <Alert color="teal">The store answers.</Alert>}
              {check.data && !check.data.ok && <Alert color="red">{check.data.error}</Alert>}
              {check.isError && <Alert color="red">{check.error.message}</Alert>}
              <Group justify="flex-end">
                <Button type="submit" loading={check.isPending}>
                  Check
                </Button>
              </Group>
            </Stack>
          </form>
        )}
      </Modal>
    </Paper>
  );
}

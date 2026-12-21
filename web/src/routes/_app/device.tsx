// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

import {
  Alert,
  Button,
  Card,
  Code,
  Group,
  Loader,
  Stack,
  Text,
  TextInput,
  Title,
} from "@mantine/core";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState, type FormEvent } from "react";
import { api, unwrap, unwrapEmpty } from "../../api/client";
import { KeyAccessFields } from "../../features/apikeys/APIKeys";
import { keyOptions, type Access, type Permission } from "../../features/apikeys/keyOptions";
import { Time } from "../../components/Time";

/** Approves the sign-in of a command-line client such as nerduictl (#88, ADR-0080). */
export const Route = createFileRoute("/_app/device")({
  validateSearch: (search: Record<string, unknown>): { code?: string } => ({
    code: typeof search.code === "string" ? search.code : undefined,
  }),
  component: DevicePage,
});

function DevicePage() {
  const { code } = Route.useSearch();
  return (
    <Stack maw={560}>
      <Title order={2}>Sign in a device</Title>
      {code ? <Approve code={code} /> : <EnterCode />}
    </Stack>
  );
}

function EnterCode() {
  const navigate = useNavigate();
  const [value, setValue] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void navigate({ to: "/device", search: { code: value.trim().toUpperCase() } });
  };
  return (
    <form onSubmit={submit}>
      <Stack gap="sm">
        <Text size="sm">Enter the code that the command-line client shows.</Text>
        <TextInput
          label="Code"
          placeholder="BCDF-GHJK"
          data-autofocus
          value={value}
          onChange={(e) => setValue(e.currentTarget.value)}
        />
        <Group>
          <Button type="submit" disabled={!value.trim()}>
            Continue
          </Button>
        </Group>
      </Stack>
    </form>
  );
}

function Approve({ code }: { code: string }) {
  const queryClient = useQueryClient();
  const [access, setAccess] = useState<Access>("full");
  const [permissions, setPermissions] = useState<Permission[]>([]);
  const [expiry, setExpiry] = useState("90");
  const request = useQuery({
    queryKey: ["device", code],
    queryFn: () => unwrap(api.GET("/api/v1/auth/device/{code}", { params: { path: { code } } })),
    retry: false,
  });
  const approve = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/api/v1/auth/device/{code}/approve", {
          params: { path: { code } },
          body: keyOptions(access, permissions, expiry),
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["api-keys"] }),
  });
  const deny = useMutation({
    mutationFn: () =>
      unwrapEmpty(api.POST("/api/v1/auth/device/{code}/deny", { params: { path: { code } } })),
  });

  if (approve.isSuccess)
    return (
      <Alert color="teal" title="Signed in">
        The client got the API key <b>{approve.data.name}</b>; return to it. You can revoke the key
        under API keys.
      </Alert>
    );
  if (deny.isSuccess)
    return (
      <Alert color="gray" title="Refused">
        The client was not signed in.
      </Alert>
    );
  if (request.isPending) return <Loader size="sm" />;
  if (request.isError)
    return (
      <Alert color="red" title="Unknown code">
        The code <Code>{code}</Code> is unknown, already used or expired. Start the sign-in again in
        the client.
      </Alert>
    );
  const d = request.data;
  return (
    <Stack gap="sm">
      <Card withBorder>
        <Stack gap={4}>
          <Text size="sm">
            <b>{d.client}</b>
            {d.host && (
              <>
                {" "}
                on <b>{d.host}</b>
              </>
            )}{" "}
            asks to sign in as you.
          </Text>
          <Text size="sm">
            Code: <Code fz="md">{d.userCode}</Code>
          </Text>
          <Text size="xs" c="dimmed">
            From {d.clientIp ?? "an unknown address"}, <Time value={d.createdAt} />
          </Text>
        </Stack>
      </Card>
      <Text size="sm">
        Approve only if you started it and the code matches the one the client shows. The client
        gets an API key with this access:
      </Text>
      <KeyAccessFields
        access={access}
        onAccess={setAccess}
        permissions={permissions}
        onPermissions={setPermissions}
        expiry={expiry}
        onExpiry={setExpiry}
      />
      {(approve.isError || deny.isError) && (
        <Alert color="red" title="Cannot answer the sign-in">
          {(approve.error ?? deny.error)?.message}
        </Alert>
      )}
      <Group justify="flex-end">
        <Button variant="default" loading={deny.isPending} onClick={() => deny.mutate()}>
          Refuse
        </Button>
        <Button
          loading={approve.isPending}
          disabled={access === "chosen" && permissions.length === 0}
          onClick={() => approve.mutate()}
        >
          Approve
        </Button>
      </Group>
    </Stack>
  );
}
